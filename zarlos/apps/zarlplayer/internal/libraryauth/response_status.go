package libraryauth

import "net/http"

// responseStatus reuses the response metadata parsed at the transport boundary.
// Copy it before callers attach context; the broker's cooldown is immutable.
func responseStatus(resp *http.Response) *HTTPError {
	if body, ok := resp.Body.(*gateBody); ok && body.status != nil {
		status := *body.status
		return &status
	}
	return httpStatus(resp)
}
