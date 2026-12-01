package rum

import (
	"hash/fnv"
	"regexp"
	"strings"
)

// StripQuery drops a URL's query and fragment. They carry search terms,
// tokens and e-mail addresses far more often than anything a page should be
// grouped by, so they never reach storage.
func StripQuery(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return u
}

var (
	// A URL in free text: a stack frame, an error message, a span name.
	textURL = regexp.MustCompile("[A-Za-z][A-Za-z0-9+.-]*://[^\\s()<>'\"`]+")
	// What a stack frame prints after its URL.
	frameLineCol = regexp.MustCompile(`:\d+:\d+$`)
)

// ScrubURLs drops the query, the fragment and any user:password@ of every URL
// in text, keeping a stack frame's trailing :line:column. An error thrown by a
// fetch prints the URL it asked for, a stack names the script with its ?v=
// and whatever else, and both are stored and shown.
func ScrubURLs(text string) string {
	if !strings.Contains(text, "://") {
		return text
	}
	return textURL.ReplaceAllStringFunc(text, scrubURL)
}

func scrubURL(u string) string {
	scheme, rest, _ := strings.Cut(u, "://")
	hostEnd := strings.IndexAny(rest, "/?#")
	if hostEnd < 0 {
		hostEnd = len(rest)
	}
	if at := strings.LastIndexByte(rest[:hostEnd], '@'); at >= 0 {
		rest = rest[at+1:]
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i] + frameLineCol.FindString(rest[i:])
	}
	return scheme + "://" + rest
}

var (
	uuidSegment = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	hexSegment  = regexp.MustCompile(`^[0-9a-fA-F]{12,}$`)
	numSegment  = regexp.MustCompile(`^[0-9][0-9_.,-]*$`)
	digit       = regexp.MustCompile(`[0-9]`)
)

// MaskRoute turns a path into the page it is an instance of:
// /orders/1842/items/7f3c9a0e2b1d4c55 becomes /orders/{id}/items/{id}. A
// segment is an identifier when it is a number, a UUID, a long hex string, or
// long, mixed with digits and unbroken by separators (a slug like
// "summer-sale-2026" is kept).
func MaskRoute(path string) string {
	path = StripQuery(path)
	if path == "" {
		return "/"
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if part == "" {
			continue
		}
		if numSegment.MatchString(part) || uuidSegment.MatchString(part) || hexSegment.MatchString(part) ||
			(len(part) >= 16 && digit.MatchString(part) && !strings.ContainsAny(part, ".-_")) {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

// stack frame locations as the three engines and the JVM print them:
//
//	at fn (https://shop.example/assets/index-D7zvQ9LB.js:1:2345)   V8
//	fn@https://shop.example/assets/index.js:1:2345                 Firefox, Safari
//	at com.shop.Cart.add(Cart.java:42)                             JVM
//	0  Shop  0x0000000100a1b2c4 Cart.add + 120 (Cart.swift:42)     Swift
var (
	// A URL frame always carries line and column; the URL may have no file
	// extension (an inline script's location is the page) and may hold a
	// port, so the last :line:column is taken. A query or fragment is
	// skipped: where it happened is the script, not its ?v=.
	urlFrame = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s()@?#]+)(?:[?#][^\s()@]*?)?:(\d+):(\d+)`)
	// Otherwise a file with an extension: Cart.java:42, Cart.swift:42.
	fileFrame = regexp.MustCompile(`(/?[^\s()@:]+\.[A-Za-z0-9]+):(\d+)(?::(\d+))?`)
)

// FirstFrame is the first file:line a stack names, as written: what the
// error card shows as where it happened.
func FirstFrame(stack string) string {
	for _, line := range strings.Split(stack, "\n") {
		if m := urlFrame.FindStringSubmatch(line); m != nil {
			return m[1] + ":" + m[2]
		}
		if m := fileFrame.FindStringSubmatch(line); m != nil {
			return m[1] + ":" + m[2]
		}
	}
	return ""
}

var (
	// A content hash a bundler put in a file name: index-D7zvQ9LB.js,
	// main.3f9a2c1b.js. A new deploy renames the file without changing the
	// error, so it must not split the group.
	bundleHash    = regexp.MustCompile(`[-.][A-Za-z0-9_]{8,}(\.[A-Za-z0-9]+)$`)
	messageNumber = regexp.MustCompile(`0x[0-9a-fA-F]+|[0-9a-fA-F]{8}-[0-9a-fA-F-]{27}|\d+(\.\d+)?`)
	quoted        = regexp.MustCompile(`'[^']{1,200}'|"[^"]{1,200}"`)
)

// Fingerprint groups errors that are the same error: the type, the message
// with its numbers and quoted data masked, and the file of the first frame
// without line, column or bundle hash. Two users hitting "Cannot read
// properties of undefined (reading 'id')" at the same place are one row, and
// so are the same crash on two builds.
func Fingerprint(errorType, message, stack string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(errorType))
	h.Write([]byte{0})
	h.Write([]byte(NormalizeMessage(message)))
	h.Write([]byte{0})
	if frame := FirstFrame(stack); frame != "" {
		file := frame[:strings.LastIndexByte(frame, ':')]
		if i := strings.LastIndexByte(file, '/'); i >= 0 {
			file = file[i+1:]
		}
		h.Write([]byte(bundleHash.ReplaceAllString(file, "$1")))
	}
	return h.Sum64()
}

// NormalizeMessage masks what varies between occurrences of one error.
func NormalizeMessage(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 500 {
		message = message[:500]
	}
	// A quoted value is masked when it looks like data (a number, an address,
	// something long); a short name such as (reading 'id') is the error's
	// own words and tells two errors apart.
	message = quoted.ReplaceAllStringFunc(message, func(q string) string {
		if len(q) > 42 || digit.MatchString(q) || strings.ContainsRune(q, '@') {
			return "'?'"
		}
		return q
	})
	return messageNumber.ReplaceAllString(message, "?")
}
