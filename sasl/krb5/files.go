package krb5

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// readFile reads a file named by the caller, at most max bytes. The FILE:
// prefix that Kerberos configurations use is accepted.
func readFile(name string, max int) ([]byte, error) {
	f, err := os.Open(strings.TrimPrefix(name, "FILE:"))
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	if len(b) > max {
		return nil, fmt.Errorf("%w: file larger than %d bytes", ErrFormat, max)
	}
	return b, nil
}
