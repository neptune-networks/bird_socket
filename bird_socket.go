package birdsocket

import (
	"bytes"
	"net"
	"regexp"
	"strings"
)

var birdReturnCodeRegex *regexp.Regexp

func init() {
	// Requests are commands encoded as a single line of text,
	// replies are sequences of lines starting with a four-digit code
	// followed by either a space (if it's the last line of the reply)
	// or a minus sign (when the reply is going to continue with the next line),
	// the rest of the line contains a textual message semantics of which depends
	// on the numeric code.

	// https://gitlab.nic.cz/labs/bird/-/blob/master/doc/reply_codes
	//
	// The terminator code is always the LAST line of the reply, so this
	// regex is only ever applied to the last line of the accumulated
	// buffer (see containsActionCompletedCode). It must not be applied
	// to arbitrary chunks: a read boundary can land mid-line such that
	// a chunk begins with bytes like "8726 up ..." (a protocol or table
	// name containing digits), which would otherwise false-match and
	// cause the read loop to exit early with a truncated reply.
	// See: https://github.com/czerwonk/bird_socket/issues/5
	birdReturnCodeRegex = regexp.MustCompile(`^([089]\d{3})`)
}

// BirdSocket encapsulates communication with Bird routing daemon
type BirdSocket struct {
	socketPath string
	bufferSize int
	conn       net.Conn
}

// BirdSocketOption applies options to BirdSocket
type Option func(*BirdSocket)

// WithBufferSize sets the buffer size for BirdSocket
func WithBufferSize(bufferSize int) Option {
	return func(s *BirdSocket) {
		s.bufferSize = bufferSize
	}
}

// NewSocket creates a new socket
func NewSocket(socketPath string, opts ...Option) *BirdSocket {
	socket := &BirdSocket{socketPath: socketPath, bufferSize: 4096}

	for _, o := range opts {
		o(socket)
	}

	return socket
}

// Query sends an ad hoc query to Bird and waits for the reply
func Query(socketPath, qry string) ([]byte, error) {
	s := NewSocket(socketPath)
	_, err := s.Connect()
	if err != nil {
		return nil, err
	}
	defer s.Close()

	return s.Query(qry)
}

// Connect connects to the Bird unix socket
func (s *BirdSocket) Connect() ([]byte, error) {
	var err error
	s.conn, err = net.Dial("unix", s.socketPath)
	if err != nil {
		return nil, err
	}

	buf := make([]byte, s.bufferSize)
	n, err := s.conn.Read(buf[:])
	if err != nil {
		return nil, err
	}

	return buf[:n], err
}

// Close closes the connection to the socket
func (s *BirdSocket) Close() {
	if s.conn != nil {
		s.conn.Close()
	}
}

// Query sends an query to Bird and waits for the reply
func (s *BirdSocket) Query(qry string) ([]byte, error) {
	_, err := s.conn.Write([]byte(strings.Trim(qry, "\n") + "\n"))
	if err != nil {
		return nil, err
	}

	output, err := s.readFromSocket(s.conn)
	if err != nil {
		return nil, err
	}

	return output, nil
}

func (s *BirdSocket) readFromSocket(conn net.Conn) ([]byte, error) {
	b := make([]byte, 0)
	buf := make([]byte, s.bufferSize)

	done := false
	for !done {
		n, err := conn.Read(buf[:])
		if err != nil {
			return nil, err
		}

		b = append(b, buf[:n]...)
		done = containsActionCompletedCode(b)
	}

	return b, nil
}

// containsActionCompletedCode reports whether the accumulated reply
// buffer ends with a BIRD terminator line. BIRD always sends the
// terminator as the final line of a reply, so we inspect only the last
// line of the buffer. Inspecting arbitrary chunks (or arbitrary line
// starts via multiline mode) yields false positives whenever a chunk
// boundary lands mid-line ahead of digits — for example inside a
// protocol or table name that contains digits.
func containsActionCompletedCode(b []byte) bool {
	return birdReturnCodeRegex.Match(lastLine(b))
}

// lastLine returns the final line of b, ignoring any trailing newlines.
// It returns an empty slice when b contains no non-newline bytes.
func lastLine(b []byte) []byte {
	end := len(b)
	for end > 0 && (b[end-1] == '\n' || b[end-1] == '\r') {
		end--
	}
	start := bytes.LastIndexByte(b[:end], '\n') + 1
	return b[start:end]
}
