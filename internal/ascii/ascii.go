// Package ascii compares protocol keywords without regard to Unicode.
package ascii

// UpperASCII returns s with ASCII letters in upper case, the form in which
// names of properties, parameters and components are compared.
func UpperASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if 'a' <= s[i] && s[i] <= 'z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'a' <= b[j] && b[j] <= 'z' {
					b[j] -= 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}
