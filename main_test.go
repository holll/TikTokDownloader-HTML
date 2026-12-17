package main

import (
	"net"
	"testing"
)

func TestResolveHostPrecedence(t *testing.T) {
	t.Setenv("HOST", "env.example")
	if got := resolveHost("cli.example"); got != "cli.example" {
		t.Errorf("CLI host = %q, want cli.example", got)
	}
	if got := resolveHost(""); got != "env.example" {
		t.Errorf("env host = %q, want env.example", got)
	}
	t.Setenv("HOST", "")
	if got := resolveHost(""); got != "127.0.0.1" {
		t.Errorf("default host = %q, want 127.0.0.1", got)
	}
	if got := net.JoinHostPort(resolveHost("[::1]"), "8080"); got != "[::1]:8080" {
		t.Errorf("IPv6 addr = %q, want [::1]:8080", got)
	}
}

func TestResolvePortPrecedence(t *testing.T) {
	t.Setenv("PORT", "9090")
	if got := resolvePort("7070"); got != "7070" {
		t.Errorf("CLI port = %q, want 7070", got)
	}
	if got := resolvePort(""); got != "9090" {
		t.Errorf("env port = %q, want 9090", got)
	}
	t.Setenv("PORT", "")
	if got := resolvePort(""); got != "8080" {
		t.Errorf("default port = %q, want 8080", got)
	}
}
