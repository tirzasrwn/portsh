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
		case "--data", "--data-raw", "--data-binary", "-d":
			i++
			if i >= len(words) {
				return curlRequest{}, errors.New("missing request body")
			}
			result.body = []byte(words[i])
		case "-k", "--insecure":
			result.insecure = true
		case "-X", "--request", "-A", "--user-agent", "-e", "--referer":
			i++
			if i >= len(words) {
				return curlRequest{}, fmt.Errorf("missing value for %s", words[i-1])
			}
		default:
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
