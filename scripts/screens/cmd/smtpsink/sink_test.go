//go:build screens

package main

import (
	"net"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSinkShouldWriteEachMessageToItsOwnFile(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go acceptLoop(ln, dir)

	for _, subject := range []string{"first", "second"} {
		msg := "Subject: " + subject + "\r\n\r\nbody of " + subject + "\r\n"
		if err := smtp.SendMail(ln.Addr().String(), nil, "ssoossh@example.com", []string{"mike@example.com"}, []byte(msg)); err != nil {
			t.Fatalf("send %s: %v", subject, err)
		}
	}

	var files []string
	for i := 0; i < 50 && len(files) < 2; i++ {
		files, _ = filepath.Glob(filepath.Join(dir, "*.eml"))
		time.Sleep(20 * time.Millisecond)
	}
	if len(files) != 2 {
		t.Fatalf("got %d files, want 2", len(files))
	}
	all := ""
	for _, f := range files {
		b, _ := os.ReadFile(f)
		all += string(b)
	}
	for _, want := range []string{"Subject: first", "body of second"} {
		if !strings.Contains(all, want) {
			t.Errorf("messages lack %q", want)
		}
	}
}
