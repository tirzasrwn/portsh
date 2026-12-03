package main

import (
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
	for _, opt := range []string{"--data-urlencode", "--json", "-F", "--form", "-T", "--upload-file"} {
		t.Run(opt, func(t *testing.T) {
			input := `curl 'https://h/api/endpoints/2/docker/containers/abc/exec' ` + opt + ` '{"a":1}'`
			_, err := parseCurl(input)
			if err == nil {
				t.Fatalf("parseCurl accepted %s", opt)
			}
			if !strings.Contains(err.Error(), opt) {
				t.Fatalf("error %q does not name %s", err, opt)
			}
		})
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
