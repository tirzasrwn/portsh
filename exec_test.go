package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRewriteExecBody(t *testing.T) {
	body, err := rewriteExecBody([]byte(`{"Cmd":["bash"],"Tty":false,"AttachStdin":true,"AttachStdout":true,"User":"root"}`), "ls -la /app")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cmd          []string
		Tty          bool
		AttachStdin  bool
		AttachStdout bool
		User         string
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Cmd, "\x00") != "/bin/sh\x00-c\x00ls -la /app" {
		t.Fatalf("Cmd = %q", got.Cmd)
	}
	if !got.Tty || got.AttachStdin || !got.AttachStdout || got.User != "root" {
		t.Fatalf("unexpected body: %+v", got)
	}
}

func TestExecURL(t *testing.T) {
	c, err := parseCurl("curl -X POST 'https://portainer:9443/api/endpoints/3/docker/v1.41/containers/abc/exec' -d '{}'")
	if err != nil {
		t.Fatal(err)
	}
	if got := execURL(c, "xyz").String(); got != "https://portainer:9443/api/endpoints/3/docker/v1.41/exec/xyz/json" {
		t.Fatalf("execURL = %q", got)
	}
}

func TestRewriteExecBodyRejectsEmptyCommand(t *testing.T) {
	if _, err := rewriteExecBody([]byte(`{}`), "  "); err == nil {
		t.Fatal("want error")
	}
}
