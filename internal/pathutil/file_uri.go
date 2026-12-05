package pathutil

import (
	"net/url"
	"path/filepath"
	"strings"
)

// FileURI renders a database path and its query as a file: URI.
//
// A Windows drive-letter path (a letter, ':', then '\' or '/') gets a leading
// "/" and forward slashes, so it renders as file:///C:/dir/db with an empty
// authority; left bare, url.URL renders file://C:\dir\db and the "C:" is read
// as an authority. Any other path renders exactly as url.URL spells it. The
// decision is lexical, never by runtime.GOOS, so it holds on every OS. UNC and
// \\?\ paths are not handled. The path and the query are encoded independently:
// a nil or empty query adds no "?".
func FileURI(path string, query url.Values) string {
	if len(path) >= 3 && isASCIILetter(path[0]) && path[1] == ':' && (path[2] == '\\' || path[2] == '/') {
		path = "/" + strings.ReplaceAll(path, "\\", "/")
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}).String()
}

// FileURIPath maps the decoded Path of a parsed file: URI back to a host path.
// It undoes the drive-letter form FileURI builds, but only where the host
// recognizes the stripped form as absolute with a volume: on Windows
// "/C:/dir/db" becomes "C:/dir/db", while on a POSIX host "/C:/dir/db" is an
// ordinary absolute path and is returned unchanged. The caller keeps its own
// scheme, host, query and emptiness checks.
func FileURIPath(decodedURLPath string) string {
	stripped := stripFileURIDrivePrefix(decodedURLPath)
	if stripped != decodedURLPath && filepath.IsAbs(stripped) && filepath.VolumeName(stripped) != "" {
		return stripped
	}
	return decodedURLPath
}

// stripFileURIDrivePrefix drops the leading "/" of "/<letter>:/..." and
// returns every other path unchanged. It is lexical and host independent;
// FileURIPath decides whether the host honors the result.
func stripFileURIDrivePrefix(path string) string {
	if len(path) >= 4 && path[0] == '/' && isASCIILetter(path[1]) && path[2] == ':' && path[3] == '/' {
		return path[1:]
	}
	return path
}

func isASCIILetter(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}
