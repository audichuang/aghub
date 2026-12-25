package lock

import "maps"

// upstreamNameKey is aghub's own: the name the source declares for a skill that
// was renamed here, which is what keeps its updates working.
const upstreamNameKey = "upstreamName"

// UpstreamName is that name, "" for a skill that still has the source's.
func UpstreamName(extra map[string]any) string {
	name, _ := extra[upstreamNameKey].(string)
	return name
}

// WithUpstreamName is extra for an entry keyed local whose source declares
// upstream, which is recorded only while the two differ.
func WithUpstreamName(extra map[string]any, upstream, local string) map[string]any {
	out := map[string]any{}
	maps.Copy(out, extra)
	if upstream == local {
		delete(out, upstreamNameKey)
	} else {
		out[upstreamNameKey] = upstream
	}
	return out
}
