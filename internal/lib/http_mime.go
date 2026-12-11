package lib

import (
	"path/filepath"
	"strings"
)

// MimeTypes is the table of Http.mimeType (stdlib.md, Media types), by lower-case extension: the
// built-in table of Go's mime package as of Go 1.27, and .md, .otf, .ttf, .woff, .woff2 and
// .webmanifest. Go's mime.TypeByExtension is not used, since it also reads the host's tables and
// so differs from one machine to the next. A change here is a change to the spec's table, which
// a test holds it to.
var MimeTypes = map[string]string{
	".ai":          "application/postscript",
	".apk":         "application/vnd.android.package-archive",
	".apng":        "image/apng",
	".avif":        "image/avif",
	".bin":         "application/octet-stream",
	".bmp":         "image/bmp",
	".com":         "application/octet-stream",
	".css":         "text/css; charset=utf-8",
	".csv":         "text/csv; charset=utf-8",
	".doc":         "application/msword",
	".docx":        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".ehtml":       "text/html; charset=utf-8",
	".eml":         "message/rfc822",
	".eps":         "application/postscript",
	".exe":         "application/octet-stream",
	".flac":        "audio/flac",
	".gif":         "image/gif",
	".gz":          "application/gzip",
	".htm":         "text/html; charset=utf-8",
	".html":        "text/html; charset=utf-8",
	".ico":         "image/vnd.microsoft.icon",
	".ics":         "text/calendar; charset=utf-8",
	".jfif":        "image/jpeg",
	".jpeg":        "image/jpeg",
	".jpg":         "image/jpeg",
	".js":          "text/javascript; charset=utf-8",
	".json":        "application/json",
	".m4a":         "audio/mp4",
	".md":          "text/markdown; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".mp3":         "audio/mpeg",
	".mp4":         "video/mp4",
	".oga":         "audio/ogg",
	".ogg":         "audio/ogg",
	".ogv":         "video/ogg",
	".opus":        "audio/ogg",
	".otf":         "font/otf",
	".pdf":         "application/pdf",
	".pjp":         "image/jpeg",
	".pjpeg":       "image/jpeg",
	".png":         "image/png",
	".ppt":         "application/vnd.ms-powerpoint",
	".pptx":        "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".ps":          "application/postscript",
	".rdf":         "application/rdf+xml",
	".rtf":         "application/rtf",
	".shtml":       "text/html; charset=utf-8",
	".svg":         "image/svg+xml",
	".text":        "text/plain; charset=utf-8",
	".tif":         "image/tiff",
	".tiff":        "image/tiff",
	".ttf":         "font/ttf",
	".txt":         "text/plain; charset=utf-8",
	".vtt":         "text/vtt; charset=utf-8",
	".wasm":        "application/wasm",
	".wav":         "audio/wav",
	".weba":        "audio/webm",
	".webm":        "video/webm",
	".webmanifest": "application/manifest+json",
	".webp":        "image/webp",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".xbl":         "text/xml; charset=utf-8",
	".xbm":         "image/x-xbitmap",
	".xht":         "application/xhtml+xml",
	".xhtml":       "application/xhtml+xml",
	".xls":         "application/vnd.ms-excel",
	".xlsx":        "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".xml":         "text/xml; charset=utf-8",
	".xsl":         "text/xml; charset=utf-8",
	".zip":         "application/zip",
}

// mimeType is Http.mimeType: the media type of path's extension, in any letter case, and false
// when the table has none.
func mimeType(path string) (string, bool) {
	t, ok := MimeTypes[strings.ToLower(filepath.Ext(path))]
	return t, ok
}
