//go:build screens

package main

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// seq keeps two messages arriving in the same nanosecond apart.
var seq atomic.Uint64

// acceptLoop serves connections until the listener closes.
func acceptLoop(ln net.Listener, dir string) {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			log.Printf("smtpsink: accept: %v", err)
			continue
		}
		go serve(c, dir)
	}
}

// serve speaks just enough SMTP for ssoosshd's mailer: every command is
// accepted, and each message body is written to its own .eml file.
func serve(c net.Conn, dir string) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { fmt.Fprint(c, s+"\r\n") }
	say("220 sink ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			say("250-sink")
			say("250 8BITMIME")
		case strings.HasPrefix(cmd, "HELO"), strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"),
			strings.HasPrefix(cmd, "RSET"), strings.HasPrefix(cmd, "NOOP"):
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			msg, err := readData(r)
			if err != nil {
				return
			}
			name := fmt.Sprintf("%d-%d.eml", time.Now().UnixNano(), seq.Add(1))
			if err := os.WriteFile(filepath.Join(dir, name), []byte(msg), 0o600); err != nil {
				say("451 " + err.Error())
				continue
			}
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}

// readData reads a message up to the lone "." line, undoing dot-stuffing.
func readData(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return "", err
		}
		if l == ".\r\n" || l == ".\n" {
			return b.String(), nil
		}
		b.WriteString(strings.TrimPrefix(l, "."))
	}
}
