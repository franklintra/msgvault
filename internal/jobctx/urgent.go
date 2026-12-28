package jobctx

import "context"

type urgentKey struct{}

// WithUrgent marks ctx as a wait for the work gate that goes ahead of other
// background work. It never asks the current holder to yield.
func WithUrgent(ctx context.Context) context.Context {
	return context.WithValue(ctx, urgentKey{}, true)
}

// Urgent reports whether a gate wait under ctx goes ahead of background work.
func Urgent(ctx context.Context) bool {
	urgent, _ := ctx.Value(urgentKey{}).(bool)
	return urgent
}
