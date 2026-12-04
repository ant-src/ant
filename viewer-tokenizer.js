import { element } from './viewer-dom.js?v=4487a6d427fff1e109e831781aac5d7e19dcd25b76db10d6c00dcdd6ea8858bd';
import { languageIdOf, syntaxOf } from './viewer-languages.js?v=8dda1cfa0ff464e93be30ce8df8dcaeb8db1bce0c7f96d4eab499290a7bc112c';
const form = (kind, start, end, multiline = false, raw = false) => ({ kind, start, end, multiline, raw });
/** The syntax data in the shape the scanner reads: forms longest marker first, words as sets. */
function grammarOf({ lineComments = [], blockComments = [], strings = [], stringPrefixes = [], keywords, regexAfter, nestedBlockComments }) {
    const forms = [
        ...lineComments.map(start => form('c', start, '', false, true)),
        ...blockComments.map(([start, end]) => ({ ...form('c', start, end, true, true), nested: nestedBlockComments })),
        ...strings.map(({ quote, end = quote, multiline, raw, doubleEnd }) => ({ ...form('s', quote, end, multiline, raw), doubleEnd })),
    ];
    return {
        // Longest marker first; the sort is stable, so on equal length a comment, listed first, wins.
        forms: forms.sort((a, b) => b.start.length - a.start.length),
        keywords: new Set(keywords),
        prefixes: new Set(stringPrefixes.map(prefix => prefix.toLowerCase())),
        regexAfter: regexAfter && new Set(regexAfter),
    };
}
/** Where a form ends from `from` on: the index after its end marker, or the line's end when it stays open. */
function closeAt(line, from, open) {
    if (!open.end)
        return [line.length, true];
    let at = from;
    while (at < line.length) {
        if (line.startsWith(open.end, at)) {
            const next = at + open.end.length;
            if (!open.doubleEnd || !line.startsWith(open.end, next))
                return [next, true];
            at = next + open.end.length;
        }
        else
            at += !open.raw && line[at] === '\\' ? 2 : 1;
    }
    return [line.length, false];
}
/** Takes the run up to `stop` as one token. */
function take(cursor, kind, stop) {
    cursor.push(kind, cursor.line.slice(cursor.at, stop));
    cursor.at = stop;
}
function close(state, closed) {
    state.open = undefined;
    if (closed.kind === 's')
        state.regexAllowed = false;
}
/** Inside a form that an earlier line or run left open: up to its end, or the whole line. */
function inside(cursor, open) {
    const [stop, closed] = open.nested ? closeNested(cursor, open) : closeAt(cursor.line, cursor.at, open);
    take(cursor, open.kind, stop);
    if (closed)
        close(cursor.state, open);
}
/** Scans an active block-comment pair until its last outstanding opener closes. */
function closeNested({ line, at, state }, open) {
    while (at < line.length) {
        if (line.startsWith(open.end, at)) {
            at += open.end.length;
            if (--state.commentDepth === 0)
                return [at, true];
        }
        else if (line.startsWith(open.start, at)) {
            state.commentDepth++;
            at += open.start.length;
        }
        else
            at++;
    }
    return [line.length, false];
}
/** Opens a form after `prefix` characters: a multi-line one as its start marker, left open; another to its end. */
function begin(cursor, opened, prefix) {
    const body = cursor.at + prefix + opened.start.length;
    take(cursor, opened.kind, opened.multiline ? body : closeAt(cursor.line, body, opened)[0]);
    if (opened.nested)
        cursor.state.commentDepth = 1;
    if (opened.multiline)
        cursor.state.open = opened;
    else
        close(cursor.state, opened);
}
/**
 * The end of a regular expression literal that starts at `at`, its flags included, honouring escapes and character
 * classes; -1 where the line has no closing slash, so the slash divides after all.
 */
function regexEnd(line, at) {
    let end = at + 1;
    let inClass = false;
    while (end < line.length) {
        const current = line[end];
        if (current === '\\') {
            end += 2;
            continue;
        }
        if (current === '/' && !inClass)
            break;
        if (current === '[')
            inClass = true;
        else if (current === ']')
            inClass = false;
        end += 1;
    }
    if (end >= line.length)
        return -1;
    end += 1;
    while (end < line.length && /[a-z]/i.test(line[end]))
        end += 1;
    return end;
}
const char = (cursor, offset = 0) => cursor.line[cursor.at + offset];
function marked(cursor) {
    const found = cursor.grammar.forms.find(candidate => cursor.line.startsWith(candidate.start, cursor.at));
    if (!found)
        return false;
    begin(cursor, found, 0);
    return true;
}
/** Where a token can start, tried in order; each takes what it recognises and says whether it did. */
const starts = [
    marked,
    function regex(cursor) {
        if (char(cursor) !== '/' || !cursor.grammar.regexAfter || !cursor.state.regexAllowed)
            return false;
        const end = regexEnd(cursor.line, cursor.at);
        if (end < 0)
            return false;
        take(cursor, 's', end);
        cursor.state.regexAllowed = false;
        return true;
    },
    function word(cursor) {
        const found = /^[A-Za-z_$][\w$]*/.exec(cursor.line.slice(cursor.at))?.[0];
        if (!found)
            return false;
        const { grammar } = cursor;
        // A declared string prefix right before a quote belongs to the string.
        const quoted = grammar.prefixes.has(found.toLowerCase())
            && grammar.forms.find(candidate => candidate.kind === 's' && cursor.line.startsWith(candidate.start, cursor.at + found.length));
        if (quoted) {
            begin(cursor, quoted, found.length);
            return true;
        }
        take(cursor, grammar.keywords.has(found) ? 'k' : '', cursor.at + found.length);
        cursor.state.regexAllowed = !!grammar.regexAfter?.has(found);
        return true;
    },
    function number(cursor) {
        const found = /^\.?\d(?:[eEpP][+-]\d|\.\d|\w)*/.exec(cursor.line.slice(cursor.at))?.[0];
        if (!found)
            return false;
        take(cursor, 'n', cursor.at + found.length);
        cursor.state.regexAllowed = false;
        return true;
    },
    function punctuation(cursor) {
        const found = char(cursor);
        take(cursor, '', cursor.at + 1);
        // After a closing bracket a slash divides; after any other punctuation it opens a regular expression.
        if (!/\s/.test(found))
            cursor.state.regexAllowed = found !== ')' && found !== ']';
        return true;
    },
];
/** Adds a run to a line's runs, joining plain text into one run between coloured ones. */
function pushRun(result, kind, value) {
    if (!value)
        return;
    const last = result.at(-1);
    if (!kind && last?.[0] === '')
        last[1] += value;
    else
        result.push([kind, value]);
}
/**
 * Splits lines into coloured runs by a language's syntax data: comments, strings, regular expressions, numbers and
 * keywords. It honours escapes and character classes, and where the data asks for regular expressions it tells one from
 * a division by what comes before the slash. State carries across lines, so a block comment or a multi-line string
 * stays coloured to its end. Without syntax a line comes back as plain text.
 */
export function tokenizer(syntax) {
    if (!syntax)
        return line => [['', line]];
    return scanLines(grammarOf(syntax), scanLine);
}
function scanLine(cursor) {
    while (cursor.at < cursor.line.length) {
        if (cursor.state.open)
            inside(cursor, cursor.state.open);
        else
            starts.find(start => start(cursor));
    }
}
function scanLines(grammar, scan) {
    const state = { open: undefined, commentDepth: 0, regexAllowed: true };
    return line => {
        const result = [];
        scan({ line, grammar, at: 0, state, push: (kind, value) => pushRun(result, kind, value) });
        return result;
    };
}
// Bash Reference Manual §§3.1.2, 3.1.3 and 3.2.1. Colour complete unquoted words without parsing their command position.
const shellGrammar = {
    ...grammarOf({ keywords: ['case', 'coproc', 'do', 'done', 'elif', 'else', 'esac', 'fi', 'for', 'function',
            'if', 'in', 'select', 'then', 'time', 'until', 'while'] }),
    forms: [
        form('s', "$'", "'"), form('s', '$"', '"'),
        form('s', "'", "'", false, true), form('s', '"', '"'),
    ],
};
const shellBoundary = /^[ \t;|&()<>]$/;
const shellWord = /^(?:[^ \t;|&()<>'"\\$]|\$(?!['"]))+/;
function scanShellLine(cursor) {
    let wordStart = true;
    while (cursor.at < cursor.line.length)
        wordStart = scanShellPart(cursor, wordStart);
}
/** Returns whether the next token begins a shell word. */
function scanShellPart(cursor, wordStart) {
    if (marked(cursor))
        return false;
    const current = char(cursor);
    if (wordStart && current === '#') {
        take(cursor, 'c', cursor.line.length);
        return false;
    }
    if (shellBoundary.test(current)) {
        take(cursor, '', cursor.at + 1);
        return true;
    }
    if (current === '\\') {
        take(cursor, '', Math.min(cursor.at + 2, cursor.line.length));
        return false;
    }
    const word = shellWord.exec(cursor.line.slice(cursor.at))[0];
    const next = char(cursor, word.length);
    const keyword = wordStart && (next === undefined || shellBoundary.test(next)) && cursor.grammar.keywords.has(word);
    take(cursor, keyword ? 'k' : '', cursor.at + word.length);
    return false;
}
export function sourceTokenizer(path) {
    const syntax = syntaxOf(path);
    const language = languageIdOf(path);
    if (syntax === undefined && (language === 'shell' || language === 'bash') && /\.(?:sh|bash)$/i.test(path)) {
        return scanLines(shellGrammar, scanShellLine);
    }
    return tokenizer(syntax);
}
/** A line's runs as nodes: coloured spans and plain text. */
export function runNodes(lineRuns) {
    return lineRuns.map(([kind, value]) => kind ? element('span', `tok-${kind}`, value) : document.createTextNode(value));
}
/** Highlights a file's lines, or a snippet of them, by the syntax of the file's language. */
export function highlighter(path) {
    const tokenize = sourceTokenizer(path);
    return line => runNodes(tokenize(line));
}
