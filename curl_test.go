package main

import "testing"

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

func TestEndpointID(t *testing.T) {
	got, err := endpointID("/api/endpoints/42/docker/containers/abc/exec")
	if err != nil {
		t.Fatal(err)
	}
	if got != "42" {
		t.Fatalf("got %q, want 42", got)
	}
}
