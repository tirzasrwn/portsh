package main

import (
	"errors"
	"io"
	"testing"

	"github.com/gorilla/websocket"
)

func TestIsSessionEnd(t *testing.T) {
	for _, err := range []error{
		io.EOF,
		io.ErrUnexpectedEOF,
		&websocket.CloseError{Code: websocket.CloseNormalClosure},
		&websocket.CloseError{Code: websocket.CloseGoingAway},
		&websocket.CloseError{Code: websocket.CloseAbnormalClosure},
	} {
		if !isSessionEnd(err) {
			t.Errorf("isSessionEnd(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		errors.New("boom"),
		&websocket.CloseError{Code: websocket.CloseProtocolError},
	} {
		if isSessionEnd(err) {
			t.Errorf("isSessionEnd(%v) = true, want false", err)
		}
	}
}
