// Package compress sends files with the content coding the client prefers: zstd, gzip or none. Deployed
// sites and the embedded web applications share it.
package compress

import (
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

// minCompressSize is the smallest file worth compressing: below it, a response fits into one
// packet either way.
const minCompressSize = 1024

// encoder is what the gzip and zstd writers have in common.
type encoder interface {
	io.WriteCloser
	Reset(w io.Writer)
}

// encoders holds the supported content codings, in order of preference.
var encoders = []struct {
	name string
	pool *sync.Pool
}{
	{"zstd", &sync.Pool{New: func() any {
		// A single-threaded encoder has no goroutines to leak when the pool drops it. The small
		// window bounds the memory of each response, here and in the browser.
		e, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(1<<20), zstd.WithLowerEncoderMem(true))
		if err != nil {
			panic(err) // the options are constant
		}
		return e
	}}},
	{"gzip", &sync.Pool{New: func() any { return gzip.NewWriter(nil) }}},
}

// Negotiate picks the index in encoders of the coding to send a file in, or -1 to send it as it
// is. It adds Vary when the answer depends on the request. header must hold the response's final
// Content-Type, Content-Encoding and Cache-Control.
func Negotiate(r *http.Request, header http.Header, size int64) int {
	if size < minCompressSize || header.Get("Content-Encoding") != "" || !compressible(header.Get("Content-Type")) ||
		hasToken(header.Values("Cache-Control"), "no-transform") {
		return -1
	}
	if !hasToken(header.Values("Vary"), "Accept-Encoding") && !hasToken(header.Values("Vary"), "*") {
		header.Add("Vary", "Accept-Encoding")
	}
	// Ranges count the bytes of the file itself.
	if r.Header.Get("Range") != "" {
		return -1
	}
	return acceptedEncoding(r.Header.Values("Accept-Encoding"))
}

// acceptedEncoding returns the index in encoders of the client's preferred coding, or -1 for none.
func acceptedEncoding(accept []string) int {
	weights := map[string]float64{}
	for _, item := range strings.Split(strings.Join(accept, ","), ",") {
		coding, params, _ := strings.Cut(item, ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding == "" {
			continue
		}
		q := 1.0
		if k, v, ok := strings.Cut(params, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
			var err error
			if q, err = strconv.ParseFloat(strings.TrimSpace(v), 64); err != nil {
				q = 0
			}
		}
		weights[coding] = q
	}
	best, bestWeight := -1, weights["identity"]
	for i, e := range encoders {
		q, ok := weights[e.name]
		if !ok {
			q = weights["*"]
		}
		if q > 0 && (q > bestWeight || (best < 0 && q == bestWeight)) {
			best, bestWeight = i, q
		}
	}
	return best
}

// hasToken reports whether a comma-separated header contains a token.
func hasToken(values []string, token string) bool {
	for _, v := range values {
		for item := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(item), token) {
				return true
			}
		}
	}
	return false
}

// compressible reports whether files of a content type usually shrink. Images, media, archives
// and WOFF fonts are compressed already.
func compressible(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	if strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml") {
		return mt != "text/event-stream"
	}
	switch mt {
	case "application/javascript", "application/json", "application/wasm", "application/x-javascript",
		"application/xml", "application/x-ndjson", "application/yaml", "application/vnd.ms-fontobject",
		"font/otf", "font/ttf", "image/bmp", "image/vnd.microsoft.icon", "image/x-icon":
		return true
	}
	return false
}

// weakETag marks a validator as covering equivalent rather than identical bytes. Ranges can't be
// combined across a weak validator, which keeps compressed and plain bytes apart (RFC 9110 §8.8.1).
func weakETag(tag string) string {
	if tag == "" || strings.HasPrefix(tag, "W/") {
		return tag
	}
	return "W/" + tag
}

// Writer compresses a response body of status ok. Other statuses, such as 304, pass through without a
// Content-Encoding.
type Writer struct {
	http.ResponseWriter
	encoding int // index in encoders
	ok       int // the status whose body is the file
	enc      encoder
	written  int64 // bytes of the file
	plain    bool
}

// NewWriter returns a writer for a coding picked by Negotiate. The caller ends the body with Finish.
func NewWriter(w http.ResponseWriter, encoding, ok int) *Writer {
	h := w.Header()
	h.Set("Content-Encoding", encoders[encoding].name)
	if tag := h.Get("ETag"); tag != "" {
		h.Set("ETag", weakETag(tag))
	}
	return &Writer{ResponseWriter: w, encoding: encoding, ok: ok}
}

func (c *Writer) WriteHeader(status int) {
	h := c.Header()
	if status == c.ok {
		h.Del("Content-Length")
		h.Del("Accept-Ranges")
	} else {
		c.plain = true
		h.Del("Content-Encoding")
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *Writer) Write(b []byte) (int, error) {
	if c.plain {
		return c.ResponseWriter.Write(b)
	}
	if c.enc == nil {
		c.enc = encoders[c.encoding].pool.Get().(encoder)
		c.enc.Reset(c.ResponseWriter)
	}
	n, err := c.enc.Write(b)
	c.written += int64(n)
	return n, err
}

// Finish completes a body of size bytes. A HEAD or 304 response has none.
func (c *Writer) Finish(size int64) {
	if c.enc == nil {
		return
	}
	enc := c.enc
	c.enc = nil
	if c.written != size {
		// Without a Content-Length, only a broken connection tells the client that the body is
		// incomplete. The encoder is dropped, since closing it would write a valid ending.
		panic(http.ErrAbortHandler)
	}
	_ = enc.Close() // fails only when the client is gone
	enc.Reset(nil)
	encoders[c.encoding].pool.Put(enc)
}
