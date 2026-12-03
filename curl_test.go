package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseCurl(t *testing.T) {
	input := `curl 'https://portainer.test:9443/api/endpoints/2/docker/containers/abc/exec' \
  -H 'Content-Type: application/json' \
  -H 'X-CSRF-Token: token value' \
  -b 'session=secret; other=value' \
  --data-raw '{"AttachStdin":true,"Cmd":["bash"]}' \
  --insecure`

	got, err := parseCurl(input)
	if err != nil {
		t.Fatal(err)
	}
	if got.url.Host != "portainer.test:9443" {
		t.Fatalf("unexpected host: %s", got.url.Host)
	}
	if got.headers.Get("Cookie") != "session=secret; other=value" {
		t.Fatalf("unexpected cookie: %s", got.headers.Get("Cookie"))
	}
	if got.headers.Get("X-CSRF-Token") != "token value" {
		t.Fatalf("unexpected CSRF token: %s", got.headers.Get("X-CSRF-Token"))
	}
	if !got.insecure {
		t.Fatal("expected insecure mode")
	}
}

func TestParseCurlAcceptsVersionedDockerAPI(t *testing.T) {
	input := `curl 'https://portainer.test/api/endpoints/3/docker/v1.47/containers/abc/exec' -H 'content-type: application/json' -b 'session=secret' --data-raw '{"AttachStdin":true,"Cmd":["sh"]}'`
	got, err := parseCurl(input)
	if err != nil {
		t.Fatal(err)
	}
	if got.url.Path != "/api/endpoints/3/docker/v1.47/containers/abc/exec" {
		t.Fatalf("unexpected path: %s", got.url.Path)
	}
}

func TestParseCurlRejectsWrongURL(t *testing.T) {
	_, err := parseCurl(`curl 'https://portainer.test/api/status' --data '{}'`)
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestShellWordsQuotedAndContinued(t *testing.T) {
	got, err := shellWords("curl \\\n'https://example.test/a b' -H \"Name: a b\"")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "https://example.test/a b", "-H", "Name: a b"}
	if len(got) != len(want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("word %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestShellWordsANSICBody(t *testing.T) {
	got, err := shellWords(`curl https://example.test --data-raw $'{"a":"b\nc"}'`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "https://example.test", "--data-raw", "{\"a\":\"b\nc\"}"}
	if len(got) != len(want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("word %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestShellWordsANSICEscapedQuote(t *testing.T) {
	got, err := shellWords(`$'it\'s'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "it's" {
		t.Fatalf("got %#v, want [it's]", got)
	}
}

func TestShellWordsANSICDecodesEscapes(t *testing.T) {
	got, err := shellWords(`$'a\tb\x41\q'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "a\tbA\\q" {
		t.Fatalf("got %#v, want [a\\tbA\\\\q]", got)
	}
}

func TestShellWordsDollarWithoutQuoteIsLiteral(t *testing.T) {
	got, err := shellWords(`curl $HOME`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "$HOME"}
	if len(got) != len(want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("word %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseCurlDataASCII(t *testing.T) {
	got, err := parseCurl(`curl 'https://h/api/endpoints/2/docker/containers/abc/exec' --data-ascii '{"a":1}'`)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.body) != `{"a":1}` {
		t.Fatalf("body = %q", got.body)
	}
}

func TestParseCurlRejectsLossyBodyFlags(t *testing.T) {
	cases := []struct{ name, want, args string }{
		{"--data-urlencode", "--data-urlencode", `--data-urlencode 'a=b'`},
		{"--data-urlencode=", "--data-urlencode", `--data-urlencode=a=b`},
		{"--json", "--json", `--json '{"a":1}'`},
		{"--json=", "--json", `--json={"a":1}`},
		{"-F", "-F", `-F 'file=@x'`},
		{"-Fattached", "-F", `-Ffile=@x`},
		{"--form", "--form", `--form 'file=@x'`},
		{"--form=", "--form", `--form=file=@x`},
		{"--form-string", "--form-string", `--form-string n=v`},
		{"-T", "-T", `-T 'file'`},
		{"-Tattached", "-T", `-Tfile`},
		{"--upload-file", "--upload-file", `--upload-file 'file'`},
		{"--upload-file=", "--upload-file", `--upload-file=file`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := `curl 'https://h/api/endpoints/2/docker/containers/abc/exec' ` + tc.args
			_, err := parseCurl(input)
			if err == nil {
				t.Fatalf("parseCurl accepted %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %s", err, tc.want)
			}
		})
	}
}

func TestShellWordsANSICHexBytes(t *testing.T) {
	got, err := shellWords(`$'\xc3\xa9'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %#v, want one word", got)
	}
	want := []byte{0xc3, 0xa9}
	if !bytes.Equal([]byte(got[0]), want) {
		t.Fatalf("got bytes % x, want % x", []byte(got[0]), want)
	}
}

func TestShellWordsANSICLineContinuation(t *testing.T) {
	got, err := shellWords("$'a\\\nb'")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "ab" {
		t.Fatalf("got %#v, want [ab]", got)
	}
}

func TestShellWordsANSICUnterminated(t *testing.T) {
	if _, err := shellWords(`$'abc`); err == nil {
		t.Fatal("shellWords accepted an unterminated $'...' string")
	}
}

func TestParseCurlANSICJSONBody(t *testing.T) {
	got, err := parseCurl("curl 'https://h/api/endpoints/2/docker/containers/abc/exec' --data-raw $'{\\n  \"a\": 1\\n}'")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": 1\n}"
	if string(got.body) != want {
		t.Fatalf("body = %q, want %q", got.body, want)
	}
	if !json.Valid(got.body) {
		t.Fatalf("body is not valid JSON: %q", got.body)
	}
}

func TestEndpointID(t *testing.T) {
	got, err := endpointID("/api/endpoints/42/docker/containers/abc/exec")
	if err != nil {
		t.Fatal(err)
	}
	if got != "42" {
		t.Fatalf("got %q, want 42", got)
	}
}
