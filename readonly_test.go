package main

import "testing"

func TestGuardReadOnly(t *testing.T) {
	cases := []struct {
		opts    options
		wantErr bool
	}{
		{options{cmd: "ls /app"}, false},
		{options{cmd: "rm -rf /"}, true},
		{options{}, true},
		{options{allowWrite: true, cmd: "rm -rf /"}, false},
		{options{allowWrite: true}, false},
	}
	for _, c := range cases {
		err := c.opts.guardReadOnly()
		if (err != nil) != c.wantErr {
			t.Errorf("guardReadOnly(%+v) = %v, wantErr %v", c.opts, err, c.wantErr)
		}
	}
}

func TestReadOnlyCheck(t *testing.T) {
	allowed := []string{
		"ls -la /app",
		"tail -n 50 /var/log/app.log",
		"grep -n log_level /app/config.yaml | head",
		"sed -n '1,40p' /app/config.yaml",
		"du -ah /app | sort -h | tail -n 20",
		"find /app -name '*.log'",
		"systemctl status app-service",
		"docker logs --tail 20 app",
		"grep -n 'log level' /app/conf",
		"awk '{print $1}' /app/f",
		"ls -lh /var/log 2>/dev/null",
		"du -sh /app/logs 2>/dev/null",
	}
	for _, cmd := range allowed {
		if err := readOnlyError(cmd); err != nil {
			t.Errorf("readOnlyError(%q) = %v, want nil", cmd, err)
		}
	}

	denied := []string{
		"rm -rf /app",
		"cp /app/config.yaml /app/config.yaml.bak",
		"mv /app/a /app/b",
		"sed -i 's/a/b/' /app/config.yaml",
		"sort -o /app/out /app/in",
		"find /app -name '*.log' -delete",
		"ls; rm -rf /tmp",
		"ls && rm -rf /tmp",
		"echo hi > /app/f",
		"cat /app/f > /app/g",
		"cat /app/$(id -u)",
		"cat /app/`id`",
		"sh -c 'rm -rf /'",
		"xargs rm",
		"systemctl restart app-service",
		"service app restart",
		"truncate -s 0 /var/log/app.log",
		"date -s now",
		"awk 'BEGIN{system(\"id\")}'",
		"sed '-i' 's/a/b/' /app/c.yaml",
		"sed --in-place 's/a/b/' /app/c.yaml",
		"find /app -name '*.log' '-delete'",
		"sort '-o' /app/out /app/in",
		"date '--set=now'",
		"sed -n '1e id' /app/x",
		"sed -n '1w /tmp/x' /app/x",
		"sort --compress-program='sh -c id' /app/x",
		"",
	}
	for _, cmd := range denied {
		if err := readOnlyError(cmd); err == nil {
			t.Errorf("readOnlyError(%q) = nil, want error", cmd)
		}
	}
}
