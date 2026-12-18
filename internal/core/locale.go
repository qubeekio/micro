package core

import "context"

type localeKey struct{}
type sourceRevisionKey struct{}

// WithSourceRevision sets the expected original revision for a translation patch.
func WithSourceRevision(ctx context.Context, rev int64) context.Context {
	return context.WithValue(ctx, sourceRevisionKey{}, rev)
}

// SourceRevision distinguishes an omitted guard from an invalid explicit zero.
func SourceRevision(ctx context.Context) (int64, bool) {
	rev, ok := ctx.Value(sourceRevisionKey{}).(int64)
	return rev, ok
}

// WithLocale carries the requested locale across transport boundaries.
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeKey{}, locale)
}

// Locale returns the requested locale, or an empty string if unspecified.
func Locale(ctx context.Context) string {
	locale, _ := ctx.Value(localeKey{}).(string)
	return locale
}
