package androidbridge

import "testing"

func TestHasXAuthCookieString(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "empty", raw: "", want: false},
		{name: "guest only", raw: "guest_id=v1%3A123; ct0=abcdef", want: false},
		{name: "auth_token only without ct0", raw: "auth_token=secret123; lang=en", want: false},
		{name: "auth_token and ct0", raw: "ct0=xyz987; auth_token=tok_abc123; twid=u%3D42", want: true},
		{name: "empty auth_token value", raw: "auth_token=; ct0=abc", want: false},
		{name: "whitespace around token", raw: "  auth_token = tok_valid  ; ct0=abc ", want: true},
		{name: "substring name mismatch", raw: "my_auth_token=fake; ct0=abc", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasXAuthCookieString(tc.raw); got != tc.want {
				t.Errorf("HasXAuthCookieString(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}
