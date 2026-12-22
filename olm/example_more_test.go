package olm_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"

	"recursiveai.org/go/onemail/olm"
)

func ExampleNewFileContext() {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("Local/com.microsoft.__Messages/Inbox/message_00001.xml")
	_, _ = w.Write([]byte("<emails><email><OPFMessageCopySubject>Hello</OPFMessageCopySubject></email></emails>"))
	_ = z.Close()

	a, err := olm.NewFileContext(context.Background(), bytes.NewReader(b.Bytes()), int64(b.Len()), olm.WithRecovery())
	if err != nil {
		fmt.Println(err)
		return
	}
	for it, err := range a.Messages() {
		if err != nil {
			fmt.Println(err)
			return
		}
		subject, _ := it.Subject()
		fmt.Println(subject, it.Provenance().Recovery.Status)
	}
	// Output: Hello live
}
