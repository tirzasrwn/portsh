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
		"grep 'a|b' /app/conf",
		"awk '{print $1}' /app/f",
		"awk -F: '{print $1}' /etc/passwd",
		"ls -lh /var/log 2>/dev/null",
		"du -sh /app/logs 2>/dev/null",
		"sort /app/f",
		"sort -n /app/f",
		"hostname",
		"hostname -f",
		"xxd /app/f",
		"sed -e's/foo/bar/' /app/f",
		"sed -ne's/foo/bar/' /app/f",
		"sed -e 's/x/y/' /app/f",
		"sed -n -e 's/x/y/p' /app/f",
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
		"sed -ni 's/a/b/p' /etc/passwd",
		"sed -i.bak 's/a/b/' /app/c.yaml",
		"sed -nf /app/script.sed /app/x",
		"sed -Ef /app/script.sed /app/x",
		"sort -o/tmp/x /etc/passwd",
		"sort -o/app/out /app/in",
		"hostname -F/etc/hostname",
		"hostname --file=/etc/hostname",
		"hostname web1",
		"awk 'BEGIN{print \"x\" | \"sh\"}'",
		"awk '@load \"x\"'",
		"xxd -r in out",
		"xxd in out",
		"xxd --revert in out",
		"sort -no/tmp/x /etc/passwd",
		"sort -uo/tmp/x /etc/passwd",
		"sort -rno/tmp/x /etc/passwd",
		"hostname -iF/etc/hostname",
		"hostname -fF/etc/hostname",
		"hostname -dF/etc/hostname",
		"sed --in-pl 's/a/b/' /app/f",
		"sed --in-p 's/a/b/' /app/f",
		"sed --expression='1w /tmp/x' /app/f",
		"sort --out=/tmp/x /app/f",
		"hostname --fil=/etc/hostname",
		"hostname --fi=/etc/hostname",
		"awk -f /app/x.awk /app/f",
		"awk -nf /app/x.awk /app/f",
		"awk --file=/app/x.awk /app/f",
		"awk --fil=/app/x.awk /app/f",
		"awk 'BEGIN{system (\"id\")}'",
		"ls || rm -rf /tmp/x",
		"ls |rm -rf /tmp/x",
		"ls ||rm -rf /tmp/x",
		"awk 'BEGIN{sys'\"tem\"'(\"id\")}'",
		"",
	}
	for _, cmd := range denied {
		if err := readOnlyError(cmd); err == nil {
			t.Errorf("readOnlyError(%q) = nil, want error", cmd)
		}
	}
}
