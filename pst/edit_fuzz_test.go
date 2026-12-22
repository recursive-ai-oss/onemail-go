package pst_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// reseal makes the checksums of the header and of every page right again, so
// that damage is judged on what it says.
func reseal(data []byte) {
	le := binary.LittleEndian
	le.PutUint32(data[4:], ndb.CRC(0, data[8:479]))
	le.PutUint32(data[524:], ndb.CRC(0, data[8:524]))
	for at := 0x4200; at+512 <= len(data); at += 512 {
		if t := data[at+496]; t >= 0x80 && t <= 0x86 && data[at+497] == t {
			le.PutUint32(data[at+500:], ndb.CRC(0, data[at:at+496]))
		}
	}
}

// FuzzEditDamaged edits a store with bytes of it changed, accepting every
// risk: the edit may be refused or fail, but it must not panic or hang.
func FuzzEditDamaged(f *testing.F) {
	base := editable(f)
	// Where the structures are: the header, the maps and every B-tree page.
	spots := []int{0, 0x4200, 0x4400}
	for at := 0x4600; at+512 <= len(base); at += 512 {
		if t := base[at+496]; (t == 0x80 || t == 0x81) && base[at+497] == t {
			spots = append(spots, at)
		}
	}
	for i := range 8 {
		f.Add([]byte{byte(i), 3, 8, 0xff, byte(i + 2), 0, 24, 1, byte(2 * i), 1, 232, 2}, i%2 == 0)
	}
	f.Fuzz(func(t *testing.T, patches []byte, sealed bool) {
		data := bytes.Clone(base)
		for p := patches[:min(len(patches), 40)]; len(p) >= 4; p = p[4:] {
			at := spots[int(p[0])%len(spots)] + int(p[1]&3)<<8 + int(p[2])
			if p[1]&4 != 0 {
				// Anywhere, blocks included.
				at = (int(p[0])<<12 + int(p[1]>>3)<<8 + int(p[2])) % len(data)
			}
			if at < len(data) {
				data[at] = p[3]
			}
		}
		if sealed {
			reseal(data)
		}
		d := &disk{recorded: recorded{data: data}}
		e, err := pst.NewEditor(d, int64(len(data)), pst.WithEditorOptions(
			ndb.AllowRisks(ndb.RiskHeaderChecksum, ndb.RiskAllocationMaps, ndb.RiskDensityList, ndb.RiskDamage)))
		if err != nil {
			if len(d.log) != 0 {
				t.Fatal("a refused file was written to")
			}
			return
		}
		defer e.Close()
		folders := e.Folders()
		for i, id := range folders[:min(len(folders), 12)] {
			ids, _ := e.Messages(id, false)
			for j, m := range ids[:min(len(ids), 4)] {
				switch (i + j) % 4 {
				case 0:
					e.DeleteMessage(m)
				case 1:
					e.MoveMessage(m, folders[(i+1)%len(folders)])
				case 2:
					e.SetProperties(m, mapi.String(mapi.PidTagSubject, "x"))
				default:
					if got, err := e.Message(m); err == nil {
						e.ReplaceMessage(m, got.Message)
					}
				}
			}
			e.AddMessage(id, sample(i, 9000))
			e.CreateFolder(id, "f", "")
		}
		e.Commit()
		for _, id := range e.Folders() {
			e.DeleteFolder(id)
		}
		e.Commit()
	})
}
