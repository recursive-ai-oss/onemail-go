package bench_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/AkmalOt/gomsg"
	"github.com/ffois/mailfmt"
	gopst "github.com/mooijtech/go-pst/v6/pkg"
	"github.com/mooijtech/go-pst/v6/pkg/properties"
	ttnef "github.com/teamwork/tnef"
	utnef "github.com/uponusolutions/tnef"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

// mapiOf is the message as Outlook would hold it.
func mapiOf(s spec) *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Add(
		mapi.String(mapi.PidTagMessageClass, "IPM.Note"),
		mapi.String(mapi.PidTagSubject, s.Subject),
		mapi.String(mapi.PidTagSenderName, s.From.Name),
		mapi.String(mapi.PidTagSenderAddressType, "SMTP"),
		mapi.String(mapi.PidTagSenderEmailAddress, s.From.Addr),
		mapi.String(mapi.PidTagSentRepresentingName, s.From.Name),
		mapi.String(mapi.PidTagSentRepresentingAddressType, "SMTP"),
		mapi.String(mapi.PidTagSentRepresentingEmailAddress, s.From.Addr),
		mapi.String(mapi.PidTagDisplayTo, s.To[0].Name+"; "+s.To[1].Name),
		mapi.String(mapi.PidTagInternetMessageId, "<"+s.ID+">"),
		mapi.Time(mapi.PidTagClientSubmitTime, s.Date),
		mapi.Time(mapi.PidTagMessageDeliveryTime, s.Date),
		mapi.String(mapi.PidTagBody, s.Text),
		mapi.Int32(mapi.PidTagInternetCodepage, 65001),
	)
	if s.HTML != "" {
		m.Props.Add(mapi.Binary(mapi.PidTagHtml, []byte(s.HTML)))
	}
	for _, p := range s.To {
		m.AddRecipient(mapi.NewRecipient(
			mapi.String(mapi.PidTagDisplayName, p.Name),
			mapi.String(mapi.PidTagAddressType, "SMTP"),
			mapi.String(mapi.PidTagEmailAddress, p.Addr),
			mapi.String(mapi.PidTagSmtpAddress, p.Addr),
			mapi.Int32(mapi.PidTagRecipientType, 1),
		))
	}
	for _, a := range s.Atts {
		m.AddAttachment(mapi.NewAttachment(
			mapi.Int32(mapi.PidTagAttachMethod, 1),
			mapi.String(mapi.PidTagAttachLongFilename, a.Name),
			mapi.String(mapi.PidTagAttachFilename, a.Name),
			mapi.String(mapi.PidTagAttachMimeTag, a.Type),
			mapi.Binary(mapi.PidTagAttachDataBinary, a.Data),
		))
	}
	return m
}

// storeMsg is what the Outlook readers are asked for.
type storeMsg struct {
	Subject, Sender, Text string
	Atts                  []sumAtt
}

func wantStore(s spec) storeMsg {
	w := storeMsg{Subject: s.Subject, Sender: s.From.Name, Text: lfs(s.Text)}
	for _, a := range s.Atts {
		w.Atts = append(w.Atts, sumAtt{a.Name, len(a.Data), a.Data})
	}
	return w
}

// --- TNEF: the body and the attachments, which is what every reader gives.

type tnefSum struct {
	Text string
	Atts []sumAtt
}

func tnefOurs(data []byte, keep taker) (s tnefSum, err error) {
	f, err := tnef.Parse(data)
	if err != nil {
		return s, err
	}
	got, err := itemSum(f.Message(), keep)
	return tnefSum{got.Text, got.Atts}, err
}

// unicodeText decodes a body handed back as the stored property: UTF-16 when
// every other byte is zero.
func unicodeText(b []byte) string {
	if len(b) >= 2 && b[1] == 0 {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		b = []byte(string(utf16.Decode(u)))
	}
	return strings.TrimRight(string(b), "\x00")
}

// tnefNoChecksums reads without verifying the attribute checksums, as the
// other TNEF readers here do.
func tnefNoChecksums(data []byte, keep taker) (s tnefSum, err error) {
	f, err := tnef.Parse(data, tnef.WithoutChecksums())
	if err != nil {
		return s, err
	}
	got, err := itemSum(f.Message(), keep)
	return tnefSum{got.Text, got.Atts}, err
}

func tnefTeamwork(data []byte, keep taker) (s tnefSum, err error) {
	d, err := ttnef.Decode(data)
	if err != nil {
		return s, err
	}
	s.Text = unicodeText(d.Body)
	for _, a := range d.Attachments {
		s.Atts = append(s.Atts, keep.held(a.Title, a.Data))
	}
	return s, nil
}

func tnefUponu(data []byte, keep taker) (s tnefSum, err error) {
	d, err := utnef.Decode(data)
	if err != nil {
		return s, err
	}
	if a, ok := utnef.AttributeByMAPIName(d.MAPIAttributes, utnef.MAPIBody); ok {
		s.Text = unicodeText(a.Data)
	}
	for _, a := range d.Attachments {
		s.Atts = append(s.Atts, keep.held(a.Title, a.Data))
	}
	return s, nil
}

func init() {
	register("ReadTNEF", func() ([]row, error) {
		var rows []row
		for _, c := range []struct {
			name string
			s    spec
		}{{"small", newSpec(4, 1500, false, 1024)}, {"attachments", newSpec(5, 3000, false, 1<<18, 1<<16, 1<<12)}} {
			// ASCII names and text: TNEF's own attributes are 8-bit, and not
			// every reader here looks at the Unicode properties beside them.
			for i := range c.s.Atts {
				c.s.Atts[i].Name = []string{"report.pdf", "figures.xlsx", "photo.jpg"}[i%3]
			}
			c.s.Text = strings.NewReplacer("é", "e", "ï", "i").Replace(c.s.Text)
			c.s.HTML = ""
			var b bytes.Buffer
			if _, err := tnef.Write(&b, mapiOf(c.s)); err != nil {
				return nil, err
			}
			data := b.Bytes()
			w := wantStore(c.s)
			want := tnefSum{w.Text, w.Atts}
			r := row{name: c.name, bytes: int64(len(data))}
			for _, l := range []struct {
				name string
				read func([]byte, taker) (tnefSum, error)
			}{{ours, tnefNoChecksums}, {"onemail-checksums", tnefOurs}, {"teamwork-tnef", tnefTeamwork}, {"uponusolutions-tnef", tnefUponu}} {
				r.contenders = append(r.contenders, contender{
					name: l.name,
					check: func() error {
						got, err := l.read(data, true)
						if err != nil {
							return err
						}
						got.Text = lfs(got.Text)
						return same(got, want)
					},
					run: func() error {
						_, err := l.read(data, false)
						return err
					},
				})
			}
			rows = append(rows, r)
		}
		return rows, nil
	})
}

// --- MSG: from a path, since not every reader takes anything else.

func msgSpec() spec { return newSpec(6, 3000, false, 1<<17, 1<<14) }

func msgFile(s spec) ([]byte, error) {
	var b bytes.Buffer
	_, err := msg.Write(&b, mapiOf(s))
	return b.Bytes(), err
}

func msgOurs(path string, keep taker) (storeMsg, error) {
	f, err := msg.Open(path)
	if err != nil {
		return storeMsg{}, err
	}
	defer f.Close()
	got, err := itemSum(f.Message(), keep)
	sender := ""
	if len(got.From) > 0 {
		sender = got.From[0].Name
	}
	return storeMsg{got.Subject, sender, got.Text, got.Atts}, err
}

func msgGomsg(path string, keep taker) (s storeMsg, err error) {
	m, err := gomsg.Open(path)
	if err != nil {
		return s, err
	}
	s.Subject, s.Sender, s.Text = m.Subject, m.SenderName, m.Body
	for _, a := range m.Attachments {
		s.Atts = append(s.Atts, keep.held(a.DisplayName(), a.Data()))
	}
	return s, nil
}

func msgMailfmt(path string, keep taker) (s storeMsg, err error) {
	d, err := mailfmt.ReadMsgFile(path)
	if err != nil {
		return s, err
	}
	s.Subject, s.Text = d.Subject, d.Body
	s.Sender, _, _ = strings.Cut(d.From, " <")
	if keep {
		// Its body is for display, with line breaks as tags.
		s.Text = strings.ReplaceAll(s.Text, "<br>", "\n")
	}
	for _, a := range d.Attachments {
		s.Atts = append(s.Atts, keep.held(a.Filename, a.Data))
	}
	return s, nil
}

func init() {
	register("ReadMSG", func() ([]row, error) {
		s := msgSpec()
		data, err := msgFile(s)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(tempDir, "bench.msg")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
		want := wantStore(s)
		r := row{name: "attachments", bytes: int64(len(data))}
		for _, l := range []struct {
			name string
			read func(string, taker) (storeMsg, error)
		}{{ours, msgOurs}, {"gomsg", msgGomsg}, {"mailfmt", msgMailfmt}} {
			r.contenders = append(r.contenders, contender{
				name: l.name,
				check: func() error {
					got, err := l.read(path, true)
					if err != nil {
						return err
					}
					got.Text = lfs(got.Text)
					return same(got, want)
				},
				run: func() error {
					_, err := l.read(path, false)
					return err
				},
			})
		}
		return []row{r}, nil
	})
}

// --- PST: enumerate every folder and message, then build.

// pstSpecs are spread over three folders.
func pstSpecs() []spec {
	s := corpusSpecs(150)
	for i := range s {
		s[i].Latin1 = false
	}
	return s
}

var pstFolders = []string{"Inbox", "Projects", "Archive"}

func buildPST(path string, specs []spec) error {
	b, err := pst.Create(path)
	if err != nil {
		return err
	}
	defer b.Close()
	var folders []*pst.FolderWriter
	for _, name := range pstFolders {
		f, err := b.IPMSubtree().CreateFolder(name, "IPF.Note")
		if err != nil {
			return err
		}
		folders = append(folders, f)
	}
	for i, s := range specs {
		if _, err := folders[i%len(folders)].AddMessage(mapiOf(s)); err != nil {
			return err
		}
	}
	_, err = b.Complete()
	return err
}

func pstOurs(data []byte, keep taker) (out []storeMsg, err error) {
	s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	defer s.Close()
	for m, err := range s.Messages() {
		if err != nil {
			return nil, err
		}
		got, err := itemSum(m, keep)
		if err != nil {
			return nil, err
		}
		sender := ""
		if len(got.From) > 0 {
			sender = got.From[0].Name
		}
		out = append(out, storeMsg{got.Subject, sender, got.Text, got.Atts})
	}
	return out, nil
}

func pstGo(data []byte, keep taker) (out []storeMsg, err error) {
	f, err := gopst.New(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer f.Cleanup()
	err = f.WalkFolders(func(folder *gopst.Folder) error {
		it, err := folder.GetMessageIterator()
		if errors.Is(err, gopst.ErrMessagesNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		for it.Next() {
			m := it.Value()
			p, ok := m.Properties.(*properties.Message)
			if !ok {
				return errors.New("not a mail message")
			}
			got := storeMsg{Subject: p.GetSubject(), Sender: p.GetSenderName(), Text: p.GetBody()}
			atts, err := m.GetAttachmentIterator()
			if errors.Is(err, gopst.ErrAttachmentsNotFound) {
				out = append(out, got)
				continue
			} else if err != nil {
				return err
			}
			for atts.Next() {
				a := atts.Value()
				name := a.GetAttachLongFilename()
				if keep {
					var b bytes.Buffer
					if _, err := a.WriteTo(&b); err != nil {
						return err
					}
					got.Atts = append(got.Atts, sumAtt{name, b.Len(), b.Bytes()})
				} else {
					n, err := a.WriteTo(io.Discard)
					if err != nil {
						return err
					}
					got.Atts = append(got.Atts, sumAtt{Name: name, Size: int(n)})
				}
			}
			if err := atts.Err(); err != nil {
				return err
			}
			out = append(out, got)
		}
		return it.Err()
	})
	return out, err
}

// checkStore compares the messages whatever order a reader lists them in.
func checkStore(got []storeMsg, specs []spec) error {
	want := make([]storeMsg, len(specs))
	for i, s := range specs {
		want[i] = wantStore(s)
	}
	for i := range got {
		got[i].Text = lfs(got[i].Text)
	}
	order := func(a, b storeMsg) int { return strings.Compare(a.Subject+a.Text, b.Subject+b.Text) }
	slices.SortFunc(got, order)
	slices.SortFunc(want, order)
	return same(got, want)
}

func init() {
	register("ReadPST", func() ([]row, error) {
		specs := pstSpecs()
		path := filepath.Join(tempDir, "read.pst")
		if err := buildPST(path, specs); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		r := row{name: "enumerate-extract", bytes: int64(len(data))}
		for _, l := range []struct {
			name string
			read func([]byte, taker) ([]storeMsg, error)
		}{{ours, pstOurs}, {"go-pst", pstGo}} {
			r.contenders = append(r.contenders, contender{
				name: l.name,
				check: func() error {
					got, err := l.read(data, true)
					if err != nil {
						return err
					}
					return checkStore(got, specs)
				},
				run: func() error {
					_, err := l.read(data, false)
					return err
				},
			})
		}
		return []row{r}, nil
	})

	register("BuildPST", func() ([]row, error) {
		specs := pstSpecs()
		path := filepath.Join(tempDir, "build.pst")
		var size int64
		for _, s := range specs {
			size += int64(len(s.Text) + len(s.HTML))
			for _, a := range s.Atts {
				size += int64(len(a.Data))
			}
		}
		build := func() error {
			os.Remove(path)
			return buildPST(path, specs)
		}
		return []row{{name: "150-messages", bytes: size, contenders: []contender{{
			name: ours,
			check: func() error {
				if err := build(); err != nil {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				got, err := pstOurs(data, true)
				if err != nil {
					return err
				}
				return checkStore(got, specs)
			},
			run: build,
		}}}}, nil
	})
}
