package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// sedWriteExec matches a sed e/w/W command inside a script argument, the
// classic way to execute or write while only reading a file.
var sedWriteExec = regexp.MustCompile(`(^|[^[:alpha:]])[ewW]([[:space:]]|$)`)

// awkSystem matches awk's system( builtin with optional whitespace before the
// parenthesis, which the literal "system(" check used to miss.
var awkSystem = regexp.MustCompile(`system[[:space:]]*\(`)

// read-only mode: default-deny allowlist of observation-only commands.
var readOnlyBins = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "grep": true,
	"egrep": true, "zgrep": true, "zcat": true, "sed": true, "awk": true,
	"jq": true, "wc": true, "sort": true, "uniq": true, "cut": true,
	"tr": true, "nl": true, "od": true, "xxd": true, "strings": true,
	"file": true, "stat": true, "du": true, "df": true, "find": true,
	"realpath": true, "readlink": true, "basename": true, "dirname": true,
	"diff": true, "cmp": true, "id": true, "whoami": true, "hostname": true,
	"uname": true, "date": true, "uptime": true, "free": true, "ps": true,
	"lsblk": true, "lsof": true, "ss": true, "netstat": true, "ip": true,
	"route": true, "journalctl": true, "dmesg": true, "printenv": true,
	"nproc": true, "getent": true, "tree": true, "which": true,
	"md5sum": true, "sha1sum": true, "sha256sum": true,
	"systemctl": true, "service": true, "docker": true, "kubectl": true,
}

// readOnlyError reports why cmd would change container state, or nil when it
// only observes. It is a best-effort gate, not a sandbox: the allowlist plus
// the shell-metacharacter ban, not a parser of every interpreter.
func readOnlyError(cmd string) error {
	if strings.TrimSpace(cmd) == "" {
		return errors.New("read-only mode: -cmd is required; the interactive shell needs -allow-write, and writes are the human's to run")
	}
	// Discarding or merging stderr changes nothing on the container, so it is
	// allowed; any remaining redirect still hits the ban below.
	cmd = strings.ReplaceAll(cmd, "2>/dev/null", "")
	cmd = strings.ReplaceAll(cmd, "2>&1", "")
	if i := strings.IndexAny(cmd, ";&><`\n\t"); i >= 0 {
		return fmt.Errorf("read-only mode: %q is not allowed", string(cmd[i]))
	}
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "${") {
		return errors.New("read-only mode: command substitution is not allowed")
	}
	if awkSystem.MatchString(cmd) || strings.Contains(cmd, "|getline") {
		return errors.New("read-only mode: interpreter escape is not allowed")
	}
	words, err := shellWords(cmd)
	if err != nil {
		return fmt.Errorf("read-only mode: %v", err)
	}
	for _, w := range words {
		if w != "|" && strings.HasPrefix(w, "|") {
			return errors.New("read-only mode: chained pipes are not allowed")
		}
	}
	var segment []string
	segments := [][]string{}
	for _, w := range words {
		if w == "|" {
			segments = append(segments, segment)
			segment = nil
			continue
		}
		segment = append(segment, w)
	}
	segments = append(segments, segment)
	for _, fields := range segments {
		if len(fields) == 0 {
			return errors.New("read-only mode: empty pipe segment")
		}
		bin := fields[0]
		if i := strings.LastIndex(bin, "/"); i >= 0 {
			bin = bin[i+1:]
		}
		if !readOnlyBins[bin] {
			return fmt.Errorf("read-only mode: %q is not on the read-only allowlist; hand this command to the human (they can run it with -allow-write)", bin)
		}
		if err := readOnlyArgs(bin, fields[1:]); err != nil {
			return err
		}
	}
	return nil
}

// shortFlag reports whether a is a single-dash option cluster, not the "-"
// stdin marker and not a long option.
func shortFlag(a string) bool {
	return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && a != "-"
}

// abbrevLong reports whether a is a long option whose name before "=" is a
// prefix of full (both written with the leading "--"). GNU getopt_long accepts
// any unambiguous abbreviation, so the gate must refuse the same spellings.
func abbrevLong(a, full string) bool {
	if !strings.HasPrefix(a, "--") || !strings.HasPrefix(full, "--") {
		return false
	}
	name := strings.TrimPrefix(a, "--")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	return name != "" && strings.HasPrefix(strings.TrimPrefix(full, "--"), name)
}

// sedShort scans a single-dash sed flag cluster up to the first value-taking
// option (e, f, l). It returns the first dangerous flag (i or f) and any
// attached value after e or l, so attached script text is not read as flags.
func sedShort(a string) (bad byte, value string) {
	for i := 1; i < len(a); i++ {
		switch a[i] {
		case 'i', 'f':
			return a[i], ""
		case 'e', 'l':
			return 0, a[i+1:]
		}
	}
	return 0, ""
}

func readOnlyArgs(bin string, args []string) error {
	has := func(prefix string) bool {
		for _, a := range args {
			if strings.HasPrefix(a, prefix) {
				return true
			}
		}
		return false
	}
	switch bin {
	case "find":
		for _, a := range args {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fls", "-fprintf":
				return fmt.Errorf("read-only mode: find %s writes", a)
			}
		}
	case "sed":
		for _, a := range args {
			if strings.HasPrefix(a, "--") {
				if abbrevLong(a, "--in-place") {
					return errors.New("read-only mode: sed in-place edit writes files")
				}
				if abbrevLong(a, "--file") {
					return errors.New("read-only mode: sed -f runs a script this gate cannot read")
				}
				if i := strings.IndexByte(a, '='); i >= 0 && sedWriteExec.MatchString(a[i+1:]) {
					return errors.New("read-only mode: sed e/w command runs or writes")
				}
				continue
			}
			if shortFlag(a) {
				bad, value := sedShort(a)
				switch bad {
				case 'i':
					return errors.New("read-only mode: sed in-place edit writes files")
				case 'f':
					return errors.New("read-only mode: sed -f runs a script this gate cannot read")
				}
				if value != "" && sedWriteExec.MatchString(value) {
					return errors.New("read-only mode: sed e/w command runs or writes")
				}
				continue
			}
			if sedWriteExec.MatchString(a) {
				return errors.New("read-only mode: sed e/w command runs or writes")
			}
		}
	case "sort", "uniq":
		for _, a := range args {
			if (shortFlag(a) && strings.Contains(a, "o")) ||
				abbrevLong(a, "--output") || abbrevLong(a, "--compress-program") {
				return fmt.Errorf("read-only mode: %s %s writes or executes", bin, a)
			}
		}
	case "awk":
		for _, a := range args {
			if awkSystem.MatchString(a) || strings.Contains(a, "|getline") {
				return errors.New("read-only mode: interpreter escape is not allowed")
			}
			if (shortFlag(a) && strings.Contains(a, "f")) || abbrevLong(a, "--file") {
				return errors.New("read-only mode: awk -f loads a script this gate cannot read")
			}
			if strings.Contains(a, "|") || strings.Contains(a, "@load") || strings.Contains(a, "@include") {
				return errors.New("read-only mode: awk output pipe or include runs commands")
			}
		}
	case "xxd":
		files := 0
		for _, a := range args {
			if a == "-r" || strings.HasPrefix(a, "--revert") {
				return errors.New("read-only mode: xxd -r writes files")
			}
			if !strings.HasPrefix(a, "-") {
				files++
			}
		}
		// ponytail: option values count as file args, so `xxd -l 16 f` is
		// refused too. The gate errs closed; parsing xxd options is not worth it.
		if files > 1 {
			return errors.New("read-only mode: xxd input output writes a file")
		}
	case "date":
		if has("-s") || has("--set") {
			return errors.New("read-only mode: date -s sets the clock")
		}
	case "hostname":
		for _, a := range args {
			if (shortFlag(a) && strings.Contains(a, "F")) || abbrevLong(a, "--file") {
				return errors.New("read-only mode: hostname -F reads a file and renames the host")
			}
			if !strings.HasPrefix(a, "-") {
				return errors.New("read-only mode: hostname <name> renames the host")
			}
		}
	case "journalctl":
		for _, a := range args {
			if strings.HasPrefix(a, "--vacuum") || a == "--rotate" || a == "--flush" {
				return errors.New("read-only mode: journalctl maintenance changes logs")
			}
		}
	case "ip":
		for _, a := range args {
			switch a {
			case "set", "add", "del", "change", "flush", "replace":
				return errors.New("read-only mode: ip " + a + " changes the network")
			}
		}
	case "systemctl", "service":
		if !anyPrefix(args, "status", "show", "cat", "list-", "is-", "--version", "--help") {
			return fmt.Errorf("read-only mode: %s only allowed with status/show/cat/list/is- subcommands", bin)
		}
	case "docker", "kubectl":
		if !anyPrefix(args, "inspect", "logs", "ps", "stats", "images", "version", "info", "get", "describe", "top") {
			return fmt.Errorf("read-only mode: %s only allowed with read subcommands", bin)
		}
	}
	return nil
}

func anyPrefix(args []string, prefixes ...string) bool {
	for _, a := range args {
		for _, p := range prefixes {
			if strings.HasPrefix(a, p) {
				return true
			}
		}
	}
	return false
}
