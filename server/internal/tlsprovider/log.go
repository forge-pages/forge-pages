package tlsprovider

import (
	"context"
	"fmt"
	"log/slog"

	"go.uber.org/zap/zapcore"
)

// logCore passes CertMagic's warnings and errors to the server's log. Lower levels contain account
// data and challenge values, so they are dropped, and only known fields are kept.
type logCore struct {
	log    *slog.Logger
	fields []zapcore.Field
}

var _ zapcore.Core = (*logCore)(nil)

var loggedFields = []string{"identifier", "identifiers", "subjects", "issuer", "challenge_type", "error"}

func (c *logCore) Enabled(l zapcore.Level) bool { return l >= zapcore.WarnLevel }

func (c *logCore) With(fields []zapcore.Field) zapcore.Core {
	return &logCore{log: c.log, fields: append(c.fields[:len(c.fields):len(c.fields)], fields...)}
}

func (c *logCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(e.Level) {
		return ce.AddCore(e, c)
	}
	return ce
}

func (c *logCore) Write(e zapcore.Entry, fields []zapcore.Field) error {
	enc := zapcore.NewMapObjectEncoder()
	for _, f := range append(c.fields[:len(c.fields):len(c.fields)], fields...) {
		f.AddTo(enc)
	}
	var attrs []slog.Attr
	for _, name := range loggedFields {
		if v, ok := enc.Fields[name]; ok {
			attrs = append(attrs, slog.String(name, clean(fmt.Sprint(v))))
		}
	}
	// The caller reports failures as errors with their consequences.
	c.log.LogAttrs(context.Background(), slog.LevelWarn, "certmagic: "+clean(e.Message), attrs...)
	return nil
}

func (c *logCore) Sync() error { return nil }
