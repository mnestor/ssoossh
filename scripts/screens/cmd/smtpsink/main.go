//go:build screens

// Command smtpsink accepts any mail on loopback and writes each message to a
// file, so the screenshot stack's ssoosshd can run with mail on.
package main

import (
	"flag"
	"log"
	"net"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:2525", "address to listen on")
	dir := flag.String("dir", ".", "where to write .eml files")
	flag.Parse()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("smtpsink: %v", err)
	}
	acceptLoop(ln, *dir)
}
