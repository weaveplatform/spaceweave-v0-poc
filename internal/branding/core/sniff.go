package core

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// Sniff names a logo's image type from its first bytes, or "" for anything
// else. It goes by content, never by a name or a header the uploader sends,
// because the type it names is the Content-Type the logo is served with.
func Sniff(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(head) >= 12 && bytes.HasPrefix(head, []byte("RIFF")) && string(head[8:12]) == "WEBP":
		return "image/webp"
	case len(head) >= 6 && bytes.HasPrefix(head, []byte{0, 0, 1, 0}) && (head[4] != 0 || head[5] != 0):
		return "image/x-icon"
	case svg(head):
		return "image/svg+xml"
	}
	return ""
}

// svg says head is UTF-8 text whose first element is <svg>, after an
// optional byte-order mark, XML declaration, comments and doctype.
func svg(head []byte) bool {
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	rest := bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	// The sniffed prefix may end mid-character; only what precedes it must
	// be valid.
	for i := 0; i < 3 && !utf8.Valid(rest) && len(rest) > 0; i++ {
		rest = rest[:len(rest)-1]
	}
	if !utf8.Valid(rest) {
		return false
	}
	for {
		rest = bytes.TrimLeft(rest, " \t\r\n")
		lower := bytes.ToLower(rest[:min(len(rest), 10)])
		var end []byte
		switch {
		case bytes.HasPrefix(lower, []byte("<?xml")):
			end = []byte("?>")
		case bytes.HasPrefix(lower, []byte("<!--")):
			end = []byte("-->")
		case bytes.HasPrefix(lower, []byte("<!doctype")):
			end = []byte(">")
		default:
			if len(rest) < 5 || !bytes.EqualFold(rest[:4], []byte("<svg")) {
				return false
			}
			return strings.IndexByte(" \t\r\n>/", rest[4]) >= 0
		}
		at := bytes.Index(rest, end)
		if at < 0 {
			return false
		}
		rest = rest[at+len(end):]
	}
}
