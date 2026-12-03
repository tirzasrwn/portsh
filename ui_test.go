package main

import (
	"strings"
	"testing"
)

var (
	idA = strings.Repeat("a", 64)
	idB = strings.Repeat("b", 64)

	execCurlText = `curl 'https://p.local/api/endpoints/1/docker/containers/` + idA + `/exec' -b 'c=1' --data '{"AttachStdout":true}'`
	logsCurlText = `curl 'https://p.local/api/endpoints/1/docker/containers/` + idA + `/logs?stdout=1' -b 'c=1'`
)

func TestContainerSegment(t *testing.T) {
	for _, tc := range []struct{ name, curl, want string }{
		{"exec", execCurlText, idA},
		{"logs", logsCurlText, idA},
		{"none", `curl https://x.local/`, ""},
		{"garbage", "not a curl", ""},
	} {
		if got := containerSegment(tc.curl); got != tc.want {
			t.Errorf("%s: containerSegment = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRewriteContainer(t *testing.T) {
	for _, tc := range []struct{ name, curl string }{
		{"exec", execCurlText},
		{"logs", logsCurlText},
	} {
		got, err := rewriteContainer(tc.curl, idB)
		if err != nil {
			t.Fatalf("%s: rewriteContainer: %v", tc.name, err)
		}
		if !strings.Contains(got, idB) || strings.Contains(got, idA) {
			t.Errorf("%s: rewrite did not swap the id: %s", tc.name, got)
		}
		if _, err := parseCurl(got); err != nil {
			t.Errorf("%s: rewritten curl does not parse: %v", tc.name, err)
		}
	}

	if _, err := rewriteContainer(`curl https://x.local/`, idB); err == nil {
		t.Error("rewriteContainer without a container segment = nil, want error")
	}
}

func TestValidContainerID(t *testing.T) {
	if !validContainerID(idA) {
		t.Error("validContainerID(64 hex) = false")
	}
	for _, bad := range []string{
		idA[:63],
		strings.Repeat("A", 64),
		"logs",
		"",
	} {
		if validContainerID(bad) {
			t.Errorf("validContainerID(%q) = true, want false", bad)
		}
	}
}
