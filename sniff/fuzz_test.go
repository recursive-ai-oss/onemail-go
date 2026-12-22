package sniff

import "testing"

func FuzzBytes(f *testing.F) {
	for _, c := range cases {
		f.Add([]byte(c.data))
	}
	f.Fuzz(func(t *testing.T, data []byte) { Bytes(data) })
}
