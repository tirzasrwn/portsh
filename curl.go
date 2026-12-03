package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

type curlRequest struct {
	url      *url.URL
	headers  http.Header
	body     []byte
	insecure bool
}

func parseCurl(input string) (curlRequest, error) {
	words, err := shellWords(input)
	if err != nil {
		return curlRequest{}, fmt.Errorf("parse cURL command: %w", err)
	}
	if len(words) == 0 || words[0] != "curl" {
		return curlRequest{}, errors.New("input must begin with curl")
	}
	result := curlRequest{headers: make(http.Header)}
	var rawURL string
	for i := 1; i < len(words); i++ {
		switch words[i] {
		case "-H", "--header":
			i++
			if i >= len(words) {
				return curlRequest{}, errors.New("missing header value")
			}
			key, value, ok := strings.Cut(words[i], ":")
			if !ok {
				return curlRequest{}, fmt.Errorf("invalid header %q", words[i])
			}
			result.headers.Add(strings.TrimSpace(key), strings.TrimSpace(value))
		case "-b", "--cookie":
			i++
			if i >= len(words) {
				return curlRequest{}, errors.New("missing cookie value")
			}
			result.headers.Set("Cookie", words[i])
		case "--data", "--data-raw", "--data-binary", "--data-ascii", "-d":
			i++
			if i >= len(words) {
				return curlRequest{}, errors.New("missing request body")
			}
			result.body = []byte(words[i])
		case "--data-urlencode", "--json", "-F", "--form", "-T", "--upload-file":
			return curlRequest{}, fmt.Errorf("%s is not supported: it changes the request body; paste the exact body instead", words[i])
		case "-k", "--insecure":
			result.insecure = true
		case "-X", "--request", "-A", "--user-agent", "-e", "--referer":
			i++
			if i >= len(words) {
				return curlRequest{}, fmt.Errorf("missing value for %s", words[i-1])
			}
		default:
			if name, ok := lossyBodyOption(words[i]); ok {
				return curlRequest{}, fmt.Errorf("%s is not supported: it changes the request body; paste the exact body instead", name)
			}
			if strings.HasPrefix(words[i], "http://") || strings.HasPrefix(words[i], "https://") {
				rawURL = words[i]
			}
		}
	}
	if rawURL == "" {
		return curlRequest{}, errors.New("cURL command does not contain an HTTP URL")
	}
	result.url, err = url.Parse(rawURL)
	if err != nil {
		return curlRequest{}, fmt.Errorf("parse exec URL: %w", err)
	}
	if !isContainerExecPath(result.url.Path) && !isContainerLogsPath(result.url.Path) {
		return curlRequest{}, errors.New("cURL URL is not a Portainer container endpoint (logs or exec); copy the POST .../containers/<id>/exec or the GET .../containers/<id>/logs request, not /api/websocket/exec")
	}
	if isContainerExecPath(result.url.Path) && (len(result.body) == 0 || !json.Valid(result.body)) {
		return curlRequest{}, errors.New("cURL request body must be valid JSON")
	}
	return result, nil
}

func lossyBodyOption(word string) (string, bool) {
	switch {
	case strings.HasPrefix(word, "--data-urlencode="):
		return "--data-urlencode", true
	case strings.HasPrefix(word, "--json="):
		return "--json", true
	case strings.HasPrefix(word, "--form="):
		return "--form", true
	case strings.HasPrefix(word, "--form-string"):
		return "--form-string", true
	case strings.HasPrefix(word, "--upload-file="):
		return "--upload-file", true
	case strings.HasPrefix(word, "-F") && len(word) > 2:
		return "-F", true
	case strings.HasPrefix(word, "-T") && len(word) > 2:
		return "-T", true
	}
	return "", false
}

func isContainerExecPath(path string) bool {
	return isContainerPath(path, "exec")
}

func isContainerLogsPath(path string) bool {
	return isContainerPath(path, "logs")
}

func isContainerPath(path, op string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i < len(parts); i++ {
		if parts[i] != "docker" {
			continue
		}
		containers := i + 1
		if containers < len(parts) && strings.HasPrefix(parts[containers], "v") {
			containers++
		}
		return containers+2 < len(parts) && parts[containers] == "containers" && parts[containers+1] != "" && parts[containers+2] == op && containers+3 == len(parts)
	}
	return false
}

func shellWords(input string) ([]string, error) {
	var words []string
	var current strings.Builder
	var quote rune
	escaped := false
	active := false
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if escaped {
			if r == '\n' {
				escaped = false
				continue
			}
			current.WriteRune(r)
			escaped = false
			active = true
			continue
		}
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				current.WriteRune(r)
			}
			active = true
			continue
		}
		if quote == '"' {
			if r == '"' {
				quote = 0
			} else if r == '\\' {
				escaped = true
			} else {
				current.WriteRune(r)
			}
			active = true
			continue
		}
		switch {
		case r == '\\':
			escaped = true
			active = true
		case r == '$' && i+1 < len(runes) && runes[i+1] == '\'':
			i += 2 // consume $'
			for i < len(runes) && runes[i] != '\'' {
				if runes[i] == '\\' && i+1 < len(runes) {
					if runes[i+1] == '\n' {
						i += 2 // line continuation
						continue
					}
					i++
					switch runes[i] {
					case 'n':
						current.WriteRune('\n')
					case 't':
						current.WriteRune('\t')
					case 'r':
						current.WriteRune('\r')
					case '\\':
						current.WriteRune('\\')
					case '\'':
						current.WriteRune('\'')
					case '"':
						current.WriteRune('"')
					case '0':
						current.WriteRune(0)
					case 'x':
						hi, okHi := hexValue(runes, i+1)
						lo, okLo := hexValue(runes, i+2)
						if okHi && okLo {
							current.WriteByte(byte(hi<<4 | lo))
							i += 2
						} else {
							current.WriteRune('\\')
							current.WriteRune('x')
						}
					default:
						current.WriteRune('\\')
						current.WriteRune(runes[i])
					}
					i++
					continue
				}
				current.WriteRune(runes[i])
				i++
			}
			if i >= len(runes) {
				return nil, errors.New("unterminated quote")
			}
			active = true
		case r == '\'' || r == '"':
			quote = r
			active = true
		case unicode.IsSpace(r):
			if active {
				words = append(words, current.String())
				current.Reset()
				active = false
			}
		default:
			current.WriteRune(r)
			active = true
		}
	}
	if escaped {
		return nil, errors.New("unfinished escape sequence")
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if active {
		words = append(words, current.String())
	}
	return words, nil
}

func hexValue(runes []rune, i int) (int, bool) {
	if i >= len(runes) {
		return 0, false
	}
	switch r := runes[i]; {
	case r >= '0' && r <= '9':
		return int(r - '0'), true
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10, true
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10, true
	}
	return 0, false
}
