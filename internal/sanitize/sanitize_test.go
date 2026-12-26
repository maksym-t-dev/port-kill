// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package sanitize

import "testing"

func TestTextStripsANSIAndControlChars(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "CSI clear screen and color",
			in:   "node\x1b[2J\x1b[31m.exe",
			want: "node.exe",
		},
		{
			name: "OSC hyperlink and title",
			in:   "\x1b]0;Evil Title\x07vite\x1b]8;;https://evil.example\x1b\\dev\x1b]8;;\x1b\\",
			want: "vitedev",
		},
		{
			name: "DCS and C1 controls",
			in:   "app\x1bPsome dcs\x1b\\\x9b31m\x85name",
			want: "appname",
		},
		{
			name: "newlines and tabs flattened",
			in:   "node\tserver.js\r\n--port=3000",
			want: "node server.js  --port=3000",
		},
		{
			name: "C0 and DEL stripped",
			in:   "proc\x00\x01\x08\x7fname",
			want: "procname",
		},
		{
			name: "Unicode bidi override stripped",
			in:   "safe\u202Eexe.fdp\u202C \u2066test\u2069",
			want: "safeexe.fdp test",
		},
		{
			name: "line separators converted to space and invisibles/tags stripped",
			in:   "a\u2028b\u2029c\u00AD\u200B\u2060\uFEFF\U000E0001d",
			want: "a b cd",
		},
		{
			name: "valid UTF-8 preserved",
			in:   "сервер-node 🚀",
			want: "сервер-node 🚀",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Text(tc.in); got != tc.want {
				t.Fatalf("Text(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMaskSecrets(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "URL credentials",
			in:   `psql postgres://admin:s3cr3tPass@localhost:5432/app`,
			want: `psql postgres://admin:***@localhost:5432/app`,
		},
		{
			name: "URL without credentials preserved",
			in:   `vite --open http://localhost:5173/dashboard`,
			want: `vite --open http://localhost:5173/dashboard`,
		},
		{
			name: "flag equals form",
			in:   `kubectl port-forward --token=my-jwt-123 --api-key="ak_live_999" pod/web 8080:80`,
			want: `kubectl port-forward --token=*** --api-key="***" pod/web 8080:80`,
		},
		{
			name: "flag space form including quoted secret",
			in:   `node app.js --password "my secret pass" --secret topsecret -p 3000`,
			want: `node app.js --password "***" --secret *** -p 3000`,
		},
		{
			name: "quoted equals form",
			in:   `node app.js "--token=abc123" --port=3000`,
			want: `node app.js "--token=***" --port=3000`,
		},
		{
			name: "env assignments in cmdline",
			in:   `FOO_TOKEN=tok123 API_KEY=key456 PORT=3000 AUTHOR=alice node server.js`,
			want: `FOO_TOKEN=*** API_KEY=*** PORT=3000 AUTHOR=alice node server.js`,
		},
		{
			name: "database-url preserves host while masking password",
			in:   `app --database-url=postgres://svc:hunter2@127.0.0.1:5432/prod`,
			want: `app --database-url=postgres://svc:***@127.0.0.1:5432/prod`,
		},
		{
			name: "bearer header",
			in:   `curl -H "Authorization: Bearer supersecret99" http://127.0.0.1:8080`,
			want: `curl -H "Authorization: Bearer ***" http://127.0.0.1:8080`,
		},
		{
			name: "preserves ports tls inspect and windows paths",
			in:   `C:\Users\dev\app\node.exe --inspect=0.0.0.0:9229 --https --tls-cert=C:\certs\dev.pem -p 3000 --port=8080`,
			want: `C:\Users\dev\app\node.exe --inspect=0.0.0.0:9229 --https --tls-cert=C:\certs\dev.pem -p 3000 --port=8080`,
		},
		{
			name: "empty-user URL",
			in:   `redis-cli -u redis://:myredispass@127.0.0.1:6379/0`,
			want: `redis-cli -u redis://:***@127.0.0.1:6379/0`,
		},
		{
			name: "URL query secret params",
			in:   `curl https://api.example.com/v1?token=abc&api_key=xyz&page=2`,
			want: `curl https://api.example.com/v1?token=***&api_key=***&page=2`,
		},
		{
			name: "header equals Authorization Bearer",
			in:   `curl --header="Authorization: Bearer tok987" https://api.example.com`,
			want: `curl --header="Authorization: Bearer ***" https://api.example.com`,
		},
		{
			name: "Authorization Basic",
			in:   `curl -H "Authorization: Basic dXNlcjpwYXNz" https://api.example.com`,
			want: `curl -H "Authorization: Basic ***" https://api.example.com`,
		},
		{
			name: "auth flag with scheme",
			in:   `cli --auth Bearer tok123 --port=8080`,
			want: `cli --auth Bearer *** --port=8080`,
		},
		{
			name: "X-API-Key header",
			in:   `curl -H "X-API-Key: key123" https://api.example.com`,
			want: `curl -H "X-API-Key: ***" https://api.example.com`,
		},
		{
			name: "JSON args",
			in:   `app '{"password":"pw","host":"db"}'`,
			want: `app '{"password":"***","host":"db"}'`,
		},
		{
			name: "suffixed secret flag",
			in:   `srv --db-password=pw -p 3000`,
			want: `srv --db-password=*** -p 3000`,
		},
		{
			name: "env flag secret",
			in:   `docker run --env=API_SECRET=sec --port=8080 app`,
			want: `docker run --env=API_SECRET=*** --port=8080 app`,
		},
		{
			name: "JVM property secret",
			in:   `java -Ddb.password=pw -jar app.jar --https --tls-cert=dev.pem`,
			want: `java -Ddb.password=*** -jar app.jar --https --tls-cert=dev.pem`,
		},
		{
			name: "standalone tokens and JWT",
			in:   `run ghp_1234567890123456789012 sk-1234567890123456789012 AKIAIOSFODNN7EXAMPLE eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U -p 3000`,
			want: `run *** *** *** *** -p 3000`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := MaskSecrets(tc.in); got != tc.want {
				t.Fatalf("MaskSecrets(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}
