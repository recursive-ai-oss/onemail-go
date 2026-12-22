package krb5

import (
	"bytes"
	"crypto/aes"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

func want(t *testing.T, name string, got []byte, hexWant string) {
	t.Helper()
	if !bytes.Equal(got, unhex(hexWant)) {
		t.Errorf("%s = %x, want %s", name, got, strings.ReplaceAll(hexWant, " ", ""))
	}
}

// RFC 3961 appendix A.1.
func TestNFold(t *testing.T) {
	for _, c := range []struct {
		bits     int
		in, want string
	}{
		{64, "012345", "be072631276b1955"},
		{56, "password", "78a07b6caf85fa"},
		{64, "Rough Consensus, and Running Code", "bb6ed30870b7f0e0"},
		{168, "password", "59e4a8ca7c0385c3c37b3f6d2000247cb6e6bd5b3e"},
		{192, "MASSACHVSETTS INSTITVTE OF TECHNOLOGY", "db3b0d8f0b061e603282b308a50841229ad798fab9540c1b"},
		{168, "Q", "518a54a2 15a8452a 518a54a2 15a8452a 518a54a2 15"},
		{168, "ba", "fb25d531 ae897449 9f52fd92 ea9857c4 ba24cf29 7e"},
		{64, "kerberos", "6b657262 65726f73"},
		{128, "kerberos", "6b657262 65726f73 7b9b5b2b 93132b93"},
		{168, "kerberos", "8372c236 344e5f15 50cd0747 e15d62ca 7a5a3bce a4"},
		{256, "kerberos", "6b657262 65726f73 7b9b5b2b 93132b93 5c9bdcda d95c9899 c4cae4de e6d6cae4"},
	} {
		want(t, c.in, nfold([]byte(c.in), c.bits/8), c.want)
	}
}

// RFC 3962 appendix B: string-to-key.
func TestStringToKeySHA1(t *testing.T) {
	x64 := strings.Repeat("X", 64)
	for _, c := range []struct {
		iterations            int
		password, salt        string
		pbkdf, key128, key256 string
	}{
		{1, "password", "ATHENA.MIT.EDUraeburn", "cdedb5281bb2f801565a1122b2563515 0ad1f7a04bb9f3a333ecc0e2e1f70837",
			"42263c6e89f4fc28b8df68ee09799f15", "fe697b52bc0d3ce14432ba036a92e65bbb52280990a2fa27883998d72af30161"},
		{2, "password", "ATHENA.MIT.EDUraeburn", "01dbee7f4a9e243e988b62c73cda935d a05378b93244ec8f48a99e61ad799d86",
			"c651bf29e2300ac27fa469d693bdda13", "a2e16d16b36069c135d5e9d2e25f896102685618b95914b467c67622225824ff"},
		{1200, "password", "ATHENA.MIT.EDUraeburn", "5c08eb61fdf71e4e4ec3cf6ba1f5512b a7e52ddbc5e5142f708a31e2e62b1e13",
			"4c01cd46d632d01e6dbe230a01ed642a", "55a6ac740ad17b4846941051e1e8b0a7548d93b0ab30a8bc3ff16280382b8c2a"},
		{5, "password", "\x12\x34\x56\x78\x78\x56\x34\x12", "d1daa78615f287e6a1c8b120d7062a49 3f98d203e6be49a6adf4fa574b6e64ee",
			"e9b23d52273747dd5c35cb55be619d8e", "97a4e786be20d81a382d5ebc96d5909cabcdadc87ca48f574504159f16c36e31"},
		{1200, x64, "pass phrase equals block size", "139c30c0966bc32ba55fdbf212530ac9 c5ec59f1a452f5cc9ad940fea0598ed1",
			"59d1bb789a828b1aa54ef9c2883f69ed", "89adee3608db8bc71f1bfbfe459486b05618b70cbae22092534e56c553ba4b34"},
		{1200, x64 + "X", "pass phrase exceeds block size", "9ccad6d468770cd51b10e6a68721be61 1a8b4d282601db3b36be9246915ec82a",
			"cb8005dc5f90179a7f02104c0018751d", "d78c5c9cb872a8c9dad4697f0bb5b2d21496c82beb2caeda2112fceea057401b"},
		{50, "\xf0\x9d\x84\x9e", "EXAMPLE.COMpianist", "6b9cf26d45455a43a5b8bb276a403b39 e7fe37a0c41e02c281ff3069e1e94f52",
			"f149c1f2e154a73452d43e7fe62a56e5", "4b6d9839f84406df1f09cc166db4b83c571848b784a3d6bdc346589a3e393f9e"},
	} {
		p, err := pbkdf2.Key(sha1.New, c.password, []byte(c.salt), c.iterations, 32)
		if err != nil {
			t.Fatal(err)
		}
		want(t, "PBKDF2", p, c.pbkdf)
		for typ, hexWant := range map[EncryptionType]string{AES128SHA1: c.key128, AES256SHA1: c.key256} {
			k, err := stringToKey(typ, c.password, c.salt, c.iterations)
			if err != nil {
				t.Fatal(err)
			}
			want(t, typ.String(), k.Value, hexWant)
		}
	}
}

// RFC 3962 appendix B: CBC with ciphertext stealing.
func TestCTS(t *testing.T) {
	block, err := aes.NewCipher([]byte("chicken teriyaki"))
	if err != nil {
		t.Fatal(err)
	}
	text := []byte("I would like the General Gau's Chicken, please, and wonton soup.")
	for n, c := range map[int]string{
		17: "c6353568f2bf8cb4d8a580362da7ff7f97",
		31: "fc00783e0efdb2c1d445d4c8eff7ed2297687268d6ecccc0c07b25e25ecfe5",
		32: "39312523a78662d5be7fcbcc98ebf5a897687268d6ecccc0c07b25e25ecfe584",
		47: "97687268d6ecccc0c07b25e25ecfe584b3fffd940c16a18c1b5549d2f838029e39312523a78662d5be7fcbcc98ebf5",
		48: "97687268d6ecccc0c07b25e25ecfe5849dad8bbb96c4cdc03bc103e1a194bbd839312523a78662d5be7fcbcc98ebf5a8",
		64: "97687268d6ecccc0c07b25e25ecfe58439312523a78662d5be7fcbcc98ebf5a84807efe836ee89a526730dbc2f7bc840 9dad8bbb96c4cdc03bc103e1a194bbd8",
	} {
		got := ctsEncrypt(block, text[:n])
		want(t, "encrypt", got, c)
		if back := ctsDecrypt(block, got); !bytes.Equal(back, text[:n]) {
			t.Errorf("decrypt %d = %q", n, back)
		}
	}
	// Every length, one block and up, comes back.
	for n := 16; n <= len(text); n++ {
		if back := ctsDecrypt(block, ctsEncrypt(block, text[:n])); !bytes.Equal(back, text[:n]) {
			t.Errorf("round trip %d = %q", n, back)
		}
	}
}

// RFC 8009 appendix A.
func TestRFC8009(t *testing.T) {
	salt := string(unhex("10DF9DD783E5BC8ACEA1730E74355F61")) + "ATHENA.MIT.EDUraeburn"
	for _, c := range []struct {
		typ                              EncryptionType
		stringKey, base, kc, ke, ki, sum string
		sealed                           [4][2]string // confounder, ciphertext
	}{
		{AES128SHA256, "089BCA48B105EA6EA77CA5D2F39DC5E7", "3705D96080C17728A0E800EAB6E0D23C",
			"B31A018A48F54776F403E9A396325DC3", "9B197DD1E8C5609D6E67C3E37C62C72E", "9FDA0E56AB2D85E1569A688696C26A6C",
			"D783671866 43D67B411CBA9139FC1DEE",
			[4][2]string{
				{"7E5895EAF2672435BAD817F545A37148", "EF85FB890BB8472F4DAB20394DCA781DAD877EDA39D50C870C0D5A0A8E48C718"},
				{"7BCA285E2FD4130FB55B1A5C83BC5B24", "84D7F30754ED987BAB0BF3506BEB09CFB55402CEF7E6877CE99E247E52D16ED4421DFDF8976C"},
				{"56AB21713FF62C0A1457200F6FA9948F", "3517D640F50DDC8AD3628722B3569D2AE07493FA8263254080EA65C1008E8FC295FB4852E7D83E1E7C48C37EEBE6B0D3"},
				{"A7A4E29A4728CE10664FB64E49AD3FAC", "720F73B18D9859CD6CCB4346115CD336C70F58EDC0C4437C5573544C31C813BCE1E6D072C186B39A413C2F92CA9B8334A287FFCBFC"},
			}},
		{AES256SHA384, "45BD806DBF6A833A9CFFC1C94589A222367A79BC21C413718906E9F578A78467",
			"6D404D37FAF79F9DF0D33568D320669800EB4836472EA8A026D16B7182460C52",
			"EF5718BE86CC84963D8BBB5031E9F5C4BA41F28FAF69E73D", "56AB22BEE63D82D7BC5227F6773F8EA7A5EB1C825160C38312980C442E5C7E49",
			"69B16514E3CD8E56B82010D5C73012B622C4D00FFC23ED1F",
			"45EE791567EEFCA37F4AC1E0222DE80D43C3BFA06699672A",
			[4][2]string{
				{"F764E9FA15C276478B2C7D0C4E5F58E4", "41F53FA5BFE7026D91FAF9BE959195A058707273A96A40F0A01960621AC612748B9BBFBE7EB4CE3C"},
				{"B80D3251C1F6471494256FFE712D0B9A", "4ED7B37C2BCAC8F74F23C1CF07E62BC7B75FB3F637B9F559C7F664F69EAB7B6092237526EA0D1F61CB20D69D10F2"},
			}},
	} {
		k, err := stringToKey(c.typ, "password", salt, 0)
		if err != nil {
			t.Fatal(err)
		}
		want(t, "string-to-key", k.Value, c.stringKey)
		base := Key{c.typ, unhex(c.base)}
		p := profiles[c.typ]
		for kind, hexWant := range map[byte]string{forChecksum: c.kc, forEncryption: c.ke, forIntegrity: c.ki} {
			derived, err := p.usageKey(base.Value, 2, kind)
			if err != nil {
				t.Fatal(err)
			}
			want(t, "derived key", derived, hexWant)
		}
		text := unhex("000102030405060708090A0B0C0D0E0F1011121314")
		sum, err := base.checksum(2, text)
		if err != nil {
			t.Fatal(err)
		}
		want(t, "checksum", sum, c.sum)
		for i, n := range []int{0, 6, 16, 21} {
			if c.sealed[i][0] == "" {
				continue
			}
			sealed, err := base.encrypt(2, unhex(c.sealed[i][0]), text[:n])
			if err != nil {
				t.Fatal(err)
			}
			want(t, "ciphertext", sealed, c.sealed[i][1])
			plain, err := base.decrypt(2, unhex(c.sealed[i][1]))
			if err != nil || !bytes.Equal(plain, text[:n]) {
				t.Errorf("decrypt = %x, %v", plain, err)
			}
		}
	}
}

// Every type detects each altered byte, another usage and another key.
func TestDecryptRefuses(t *testing.T) {
	for _, typ := range defaultTypes {
		k, err := randomKey(typ)
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := k.encryptRandom(5, []byte("a message longer than one block"))
		if err != nil {
			t.Fatal(err)
		}
		for i := range sealed {
			altered := bytes.Clone(sealed)
			altered[i] ^= 1
			if _, err := k.decrypt(5, altered); !errors.Is(err, ErrIntegrity) {
				t.Fatalf("%s: byte %d altered: %v", typ, i, err)
			}
		}
		other, _ := randomKey(typ)
		for _, err := range []error{second(k.decrypt(6, sealed)), second(other.decrypt(5, sealed)), second(k.decrypt(5, sealed[:20]))} {
			if !errors.Is(err, ErrIntegrity) {
				t.Errorf("%s: %v", typ, err)
			}
		}
	}
	for _, typ := range []EncryptionType{1, 3, 16, 23} {
		if _, err := stringToKey(typ, "p", "s", 0); !errors.Is(err, ErrEncryptionType) || !strings.Contains(err.Error(), typ.String()) {
			t.Errorf("type %d: %v", typ, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }
