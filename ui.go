package main

import (
	"errors"
	"regexp"
	"strings"
)

var (
	containerPath = regexp.MustCompile(`/containers/[^/?#]+`)
	fullIDRE      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// validContainerID accepts a full 64-hex Docker container id only.
func validContainerID(s string) bool {
	return fullIDRE.MatchString(s)
}

// containerSegment returns the literal container segment from a stored curl.
func containerSegment(curlText string) string {
	req, err := parseCurl(curlText)
	if err != nil {
		return ""
	}
	loc := containerPath.FindStringIndex(req.url.Path)
	if loc == nil {
		return ""
	}
	return strings.TrimPrefix(req.url.Path[loc[0]:loc[1]], "/containers/")
}

// rewriteContainer swaps the container id in the curl's URL path.
func rewriteContainer(curlText, id string) (string, error) {
	req, err := parseCurl(curlText)
	if err != nil {
		return "", err
	}
	loc := containerPath.FindStringIndex(req.url.Path)
	if loc == nil {
		return "", errors.New("curl has no container in its path")
	}
	newPath := req.url.Path[:loc[0]] + "/containers/" + id + req.url.Path[loc[1]:]
	if !strings.Contains(curlText, req.url.Path) {
		return "", errors.New("cannot locate the URL in the curl")
	}
	return strings.Replace(curlText, req.url.Path, newPath, 1), nil
}
