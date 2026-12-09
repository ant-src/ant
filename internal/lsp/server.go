// Package lsp is the language server behind ant lsp: it speaks the Language Server
// Protocol over a stream, analyzing each open document as the root of its own program.
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"runtime/debug"
	"slices"
	"strings"

	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
)

// Server is one language server, serving one client.
type Server struct {
	conn *conn
	log  *log.Logger
	// utf16 says positions count UTF-16 code units; false means bytes (utf-8).
	utf16 bool
	docs  map[string]*document // open documents by URI
	// gen counts changes; an analysis is cached for the generation it was made in.
	gen      int
	cache    map[string]*analysis
	cacheGen int
	roots    []string // the workspace folders' paths
	prelude  *document
	// load loads the program rooted at path with the open documents' text as sources, for
	// analysis; nil loads a program with Recover, as an editor needs. A REPL loads a session
	// input instead (Complete).
	load func(path string, sources map[string]string) (*loader.Program, []loader.Diagnostic)
	// packages finds the packages a program imports, without fetching any, and resetPackages
	// forgets what it read of the projects, which is read again after every change. With none
	// an import of a package does not resolve, as in a host that gives programs their sources.
	packages      loader.Packages
	resetPackages func()
	// openPackages reads packages from the open documents, made again whenever they change.
	openPackages bool
	// builtins are the built-in packages of the host whose programs are analyzed.
	builtins []loader.Builtin
	caps     ClientCapabilities
	files    map[string]*workspaceFile // the open documents, parsed, by path
	disk     map[string]*workspaceFile // the files under the workspace folders, parsed, by path
	// walked is what the last walk of the workspace folders found on disk, while diskGen was
	// walkedGen. It stands while the client watches the files for the server (watching) and
	// reports no change; otherwise each walk walks again.
	walked    []*workspaceFile
	walkedGen int
	// unreadable lists the files and directories the last walk could not read.
	unreadable []string
	diskGen    int
	watching   bool

	initialized bool
	shutdown    bool
	exitCode    int
}

// An Option configures a server, or the analysis of ant code.
type Option func(*Server)

// WithPackages lets the programs that are analyzed import packages, through packages, which
// must not fetch: the language server reads what the store holds, and a package it lacks is an
// error whose message names ant check. reset, when not nil, forgets what packages read of the
// projects, so that an ant.json or a lock that changed is read again.
func WithPackages(packages loader.Packages, reset func()) Option {
	return func(s *Server) { s.packages, s.resetPackages = packages, reset }
}

// WithBuiltins gives the built-in packages of the host that runs the programs that are analyzed
// (spec/packages.md section 12). An import of one binds its declaration file, which the server
// gives a client through ant/source under the URI that pkg.BuiltinFile names.
func WithBuiltins(builtins []loader.Builtin) Option {
	return func(s *Server) { s.builtins = builtins }
}

// WithOpenPackages lets the programs that are analyzed import packages from the ant.vendor of
// a project whose files are open documents: its ant.json, its lock, and the files of its
// ant.vendor, ant.json files too. It is for a client with no disk, as the online editor: nothing
// is read from a disk or fetched (spec/packages.md section 10).
func WithOpenPackages() Option {
	return func(s *Server) { s.openPackages = true }
}

// Serve runs a server over r and w until the client sends exit or the stream ends, logging to
// logw, and returns the exit status.
func Serve(ctx context.Context, r io.Reader, w io.Writer, logw io.Writer, opts ...Option) int {
	s := &Server{
		conn:  &conn{r: bufio.NewReaderSize(r, 1<<20), w: w},
		log:   log.New(logw, "ant lsp: ", 0),
		utf16: true,
		docs:  map[string]*document{},
		cache: map[string]*analysis{},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s.run(ctx)
}

func (s *Server) run(ctx context.Context) int {
	for {
		if ctx.Err() != nil {
			return 1
		}
		m, err := s.conn.read()
		if err != nil {
			if err == errClosed {
				return 1 // only exit after shutdown ends with 0
			}
			var re *rpcError
			if e, ok := err.(*rpcError); ok {
				re = e
			}
			if re != nil {
				s.conn.fail(null, re.Code, re.Message)
				continue
			}
			s.log.Printf("read: %v", err)
			return 1
		}
		if m.Method == "" {
			continue // a response to a request of ours; none is outstanding
		}
		if done := s.handle(m); done {
			return s.exitCode
		}
	}
}

// handle dispatches one request or notification and reports whether the client said exit.
func (s *Server) handle(m *message) (exit bool) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Printf("%s: panic: %v\n%s", m.Method, r, debug.Stack())
			if m.request() {
				s.conn.fail(m.ID, codeInternalError, fmt.Sprintf("internal error: %v", r))
			}
		}
	}()
	switch m.Method {
	case "initialize":
		var params InitializeParams
		s.params(m, &params)
		s.conn.reply(m.ID, s.initialize(&params))
		return false
	case "initialized":
		s.initialized = true
		if s.caps.Workspace.DidChangeWatchedFiles.DynamicRegistration {
			// The client says when a .ant file changes on disk, so a walk of the workspace
			// folders stands until then (walk), and when a project file or a lock does, which
			// change what the imports of packages name.
			s.watching = true
			s.conn.request(1, "client/registerCapability", map[string]any{"registrations": []map[string]any{{
				"id": "ant-files", "method": "workspace/didChangeWatchedFiles",
				"registerOptions": map[string]any{"watchers": []map[string]any{
					{"globPattern": "**/*.ant"}, {"globPattern": "**/ant.json"}, {"globPattern": "**/ant.lock"}, {"globPattern": "**/*.ant.lock"},
				}},
			}}})
		}
		return false
	case "shutdown":
		s.shutdown = true
		s.conn.reply(m.ID, nil)
		return false
	case "exit":
		if !s.shutdown {
			s.exitCode = 1
		}
		return true
	case "$/cancelRequest", "$/setTrace", "workspace/didChangeConfiguration":
		return false
	}
	if !s.initialized && m.Method != "initialize" {
		if m.request() {
			s.conn.fail(m.ID, codeServerNotInit, "the server is not initialized")
		}
		return false
	}
	result, err := s.dispatch(m)
	if m.request() {
		if err != nil {
			s.conn.fail(m.ID, err.Code, err.Message)
		} else {
			s.conn.reply(m.ID, result)
		}
	} else if err != nil {
		s.log.Printf("%s: %s", m.Method, err.Message)
	}
	return false
}

// params decodes a message's params into v, tolerating absent ones.
func (s *Server) params(m *message, v any) *rpcError {
	if len(m.Params) == 0 || string(m.Params) == "null" {
		return nil
	}
	if err := json.Unmarshal(m.Params, v); err != nil {
		return &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	return nil
}

// dispatch answers the requests and notifications of the protocol.
func (s *Server) dispatch(m *message) (any, *rpcError) {
	switch m.Method {
	case "textDocument/didOpen":
		var p DidOpenTextDocumentParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		s.docs[p.TextDocument.URI] = newDocument(p.TextDocument.URI, p.TextDocument.Version, p.TextDocument.Text)
		s.changed()
		s.publishAll()
	case "textDocument/didChange":
		var p DidChangeTextDocumentParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		d, ok := s.docs[p.TextDocument.URI]
		if !ok {
			return nil, nil
		}
		d.version = p.TextDocument.Version
		d.apply(p.ContentChanges, s.utf16)
		s.changed()
		s.publishAll()
	case "textDocument/didClose":
		var p DidCloseTextDocumentParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		if _, ok := s.docs[p.TextDocument.URI]; ok {
			delete(s.docs, p.TextDocument.URI)
			s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: p.TextDocument.URI, Diagnostics: []Diagnostic{}})
			s.changed()
			s.publishAll()
		}
	case "textDocument/didSave":
		// The text is the document's; nothing changes.
	case "workspace/didChangeWatchedFiles":
		s.diskGen++
		s.changed()
		s.publishAll()
	case "workspace/didChangeWorkspaceFolders":
		var p struct {
			Event struct {
				Added   []WorkspaceFolder `json:"added"`
				Removed []WorkspaceFolder `json:"removed"`
			} `json:"event"`
		}
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		for _, f := range p.Event.Removed {
			s.roots = slices.DeleteFunc(s.roots, func(r string) bool { return r == uriPath(f.URI) })
		}
		for _, f := range p.Event.Added {
			s.roots = append(s.roots, uriPath(f.URI))
		}
		s.diskGen++
	case "textDocument/completion":
		var p CompletionParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.completion(&p), nil
	case "textDocument/hover":
		var p TextDocumentPositionParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.hover(&p), nil
	case "textDocument/signatureHelp":
		var p SignatureHelpParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.signatureHelp(&p), nil
	case "textDocument/definition":
		var p TextDocumentPositionParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.definition(&p), nil
	case "textDocument/references":
		var p ReferenceParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.references(&p), nil
	case "textDocument/documentHighlight":
		var p TextDocumentPositionParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.highlight(&p), nil
	case "textDocument/prepareRename":
		var p TextDocumentPositionParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.prepareRename(&p)
	case "textDocument/rename":
		var p RenameParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.rename(&p)
	case "textDocument/codeLens":
		var p CodeLensParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.codeLenses(&p), nil
	case "textDocument/documentSymbol":
		var p DocumentSymbolParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.documentSymbols(&p), nil
	case "workspace/symbol":
		var p WorkspaceSymbolParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.workspaceSymbols(&p), nil
	case "textDocument/formatting":
		var p DocumentFormattingParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.formatting(&p), nil
	case "textDocument/foldingRange":
		var p FoldingRangeParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.foldingRanges(&p), nil
	case "textDocument/selectionRange":
		var p SelectionRangeParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.selectionRanges(&p), nil
	case "textDocument/semanticTokens/full":
		var p SemanticTokensParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.semanticTokens(&p), nil
	case "textDocument/inlayHint":
		var p InlayHintParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.inlayHints(&p), nil
	case "textDocument/codeAction":
		var p CodeActionParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		return s.codeActions(&p), nil
	case "ant/source":
		var p SourceParams
		if err := s.params(m, &p); err != nil {
			return nil, err
		}
		if p.URI == preludeURI {
			return s.preludeDoc().text, nil
		}
		for _, b := range s.builtins {
			if p.URI == pkg.BuiltinFile(b.Path, b.Version) {
				return b.Src, nil
			}
		}
		return nil, &rpcError{Code: codeInvalidParams, Message: "no such document: " + p.URI}
	default:
		if m.request() {
			return nil, &rpcError{Code: codeMethodNotFound, Message: "unknown method " + m.Method}
		}
	}
	return nil, nil
}

// changed notes that a document changed, so that every analysis is made again.
func (s *Server) changed() { s.gen++ }

// doc returns the open document at uri when it is a file the server analyzes, the prelude's
// own document for its URI, or nil.
func (s *Server) doc(uri string) *document {
	if uri == preludeURI {
		return s.preludeDoc()
	}
	d, ok := s.docs[uri]
	if !ok || d.path == "" {
		return nil
	}
	return d
}

// byPath maps each open file's path to its document.
func (s *Server) byPath() map[string]*document {
	out := make(map[string]*document, len(s.docs))
	for _, d := range s.docs {
		if d.path != "" {
			out[d.path] = d
		}
	}
	return out
}

// initialize answers the client's first request: the server's capabilities, and the position
// encoding, utf-8 when the client offers it.
func (s *Server) initialize(p *InitializeParams) InitializeResult {
	s.caps = p.Capabilities
	for _, f := range p.WorkspaceFolders {
		s.roots = append(s.roots, uriPath(f.URI))
	}
	if len(s.roots) == 0 && p.RootURI != "" {
		s.roots = append(s.roots, uriPath(p.RootURI))
	}
	encoding := "utf-16"
	if slices.Contains(p.Capabilities.General.PositionEncodings, "utf-8") {
		encoding, s.utf16 = "utf-8", false
	}
	return InitializeResult{
		ServerInfo: ServerInfo{Name: "ant lsp"},
		Capabilities: ServerCapabilities{
			PositionEncoding:           encoding,
			TextDocumentSync:           TextDocumentSyncOptions{OpenClose: true, Change: 2},
			CompletionProvider:         &CompletionOptions{TriggerCharacters: []string{".", "|", "<", "/", "\"", "{", "("}},
			HoverProvider:              true,
			SignatureHelpProvider:      &SignatureHelpOptions{TriggerCharacters: []string{"(", ","}, RetriggerCharacters: []string{","}},
			DefinitionProvider:         true,
			ReferencesProvider:         true,
			DocumentHighlightProvider:  true,
			DocumentSymbolProvider:     true,
			CodeLensProvider:           &CodeLensOptions{},
			WorkspaceSymbolProvider:    true,
			CodeActionProvider:         &CodeActionOptions{CodeActionKinds: []string{"quickfix"}},
			DocumentFormattingProvider: true,
			RenameProvider:             &RenameOptions{PrepareProvider: true},
			FoldingRangeProvider:       true,
			SelectionRangeProvider:     true,
			SemanticTokensProvider:     &SemanticTokensOptions{Legend: semanticLegend, Full: true},
			InlayHintProvider:          true,
		},
	}
}

// markdown wraps text as markdown content.
func markdown(text string) *MarkupContent {
	return &MarkupContent{Kind: "markdown", Value: text}
}

// code wraps Ant source as a fenced block.
func code(src string) string {
	return "```ant\n" + strings.TrimRight(src, "\n") + "\n```"
}
