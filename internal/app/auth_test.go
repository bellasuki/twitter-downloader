package app

import "testing"

func TestParseCookieInputFormats(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantToken string
		wantCT0   string
		wantErr   bool
	}{
		{
			name:      "http cookie header",
			input:     "Cookie: guest_id=v1; auth_token=abc123def; ct0=xyz789; lang=zh",
			wantToken: "abc123def",
			wantCT0:   "xyz789",
		},
		{
			name:      "multiline key value",
			input:     "auth_token=tok_line_1\nct0=ct0_line_2",
			wantToken: "tok_line_1",
			wantCT0:   "ct0_line_2",
		},
		{
			name:      "json cookie editor array",
			input:     `[{"name":"auth_token","value":"json_tok"},{"name":"ct0","value":"json_ct0"}]`,
			wantToken: "json_tok",
			wantCT0:   "json_ct0",
		},
		{
			name:      "netscape cookies.txt",
			input:     "# Netscape HTTP Cookie File\n.x.com\tTRUE\t/\tTRUE\t1900000000\tauth_token\tnet_tok\n.x.com\tTRUE\t/\tTRUE\t1900000000\tct0\tnet_ct0\n",
			wantToken: "net_tok",
			wantCT0:   "net_ct0",
		},
		{
			name:    "missing ct0",
			input:   "auth_token=only_token",
			wantErr: true,
		},
		{
			name:    "empty",
			input:   "   ",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tok, ct0, err := ParseCookieInput(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got tok=%q ct0=%q", tok, ct0)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tok != tc.wantToken || ct0 != tc.wantCT0 {
				t.Fatalf("got (%q, %q), want (%q, %q)", tok, ct0, tc.wantToken, tc.wantCT0)
			}
		})
	}
}
