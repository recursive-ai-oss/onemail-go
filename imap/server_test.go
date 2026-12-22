package imap_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
)

// fakeServer answers on loopback. replies maps a command ("LOGIN", "UID
// FETCH") to the lines sent before its OK; a reply that starts with "NO " or
// "BAD " is the completion itself.
type fakeServer struct {
	address  string
	greeting string
	replies  map[string]string
	// injectAfterOK follows the OK of a command in the same write.
	injectAfterOK string

	mu       sync.Mutex
	received []string
	listener net.Listener
	done     sync.WaitGroup
}

func newFakeServer(greeting string, replies map[string]string) *fakeServer {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	s := &fakeServer{address: l.Addr().String(), greeting: greeting, replies: replies, listener: l}
	s.done.Add(1)
	go s.serve()
	return s
}

func (s *fakeServer) close() {
	s.listener.Close()
	s.done.Wait()
}

func (s *fakeServer) commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.received...)
}

func (s *fakeServer) serve() {
	defer s.done.Done()
	c, err := s.listener.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	r := bufio.NewReader(c)
	fmt.Fprintf(c, "%s\r\n", s.greeting)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		// Literals: take the bytes and the rest of the line.
		for strings.HasSuffix(line, "}") {
			n, err := strconv.Atoi(line[strings.LastIndexByte(line, '{')+1 : len(line)-1])
			if err != nil {
				break
			}
			fmt.Fprint(c, "+ go\r\n")
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return
			}
			rest, _ := r.ReadString('\n')
			line = line[:strings.LastIndexByte(line, '{')] + strings.TrimRight(rest, "\r\n")
		}
		tag, command, _ := strings.Cut(line, " ")
		words := strings.Fields(command)
		verb := ""
		if len(words) > 0 {
			verb = words[0]
		}
		if verb == "UID" && len(words) > 1 {
			verb += " " + words[1]
		}
		s.mu.Lock()
		s.received = append(s.received, command)
		s.mu.Unlock()
		reply := s.replies[verb]
		switch {
		case reply == "DROP":
			return
		case verb == "IDLE":
			fmt.Fprintf(c, "+ idling\r\n%s", reply)
			if strings.HasSuffix(reply, "DROP") {
				return
			}
			if done, _ := r.ReadString('\n'); done != "DONE\r\n" {
				return
			}
			fmt.Fprintf(c, "%s OK done\r\n", tag)
		case strings.HasPrefix(reply, "NO "), strings.HasPrefix(reply, "BAD "):
			fmt.Fprintf(c, "%s %s\r\n", tag, reply)
		default:
			fmt.Fprintf(c, "%s%s OK done\r\n%s", reply, tag, s.injectAfterOK)
		}
	}
}
