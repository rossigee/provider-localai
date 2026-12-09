package clients

import (
	"fmt"
	"testing"

	laiclient "github.com/rossigee/localai-client/client"
)

func TestIsNameTaken(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"409 conflict", &laiclient.APIError{StatusCode: 409, Body: "conflict"}, true},
		{"400 duplicate name", &laiclient.APIError{StatusCode: 400, Body: `{"error":{"code":400,"message":"you already have a connection named \"Kubernetes itx-master\" for this add-on; choose another name"}}`}, true},
		{"wrapped 400 duplicate", fmt.Errorf("post: %w", &laiclient.APIError{StatusCode: 400, Body: "you already have a connection named \"x\""}), true},
		{"400 other validation", &laiclient.APIError{StatusCode: 400, Body: `{"error":{"message":"a tool-only connection does not listen"}}`}, false},
		{"404", &laiclient.APIError{StatusCode: 404, Body: "not found"}, false},
		{"500 duplicate-sounding body", &laiclient.APIError{StatusCode: 500, Body: "already have a connection named"}, false},
		{"nil", nil, false},
		{"plain error", fmt.Errorf("boom"), false},
	}
	for _, tc := range cases {
		if got := IsNameTaken(tc.err); got != tc.want {
			t.Errorf("%s: IsNameTaken = %v, want %v", tc.name, got, tc.want)
		}
	}
}
