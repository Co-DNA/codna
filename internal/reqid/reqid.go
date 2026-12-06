// Package reqid carries a request's id through a context, so what a request
// caused -- a log line, an audit row -- can be matched to it, from the HTTP
// layer down to the services that never see a request.
package reqid

import "context"

type key struct{}

// With returns ctx carrying id.
func With(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, key{}, id)
}

// From returns the request id in ctx, or "" outside a request.
func From(ctx context.Context) string {
	id, _ := ctx.Value(key{}).(string)
	return id
}
