package charset

import "strconv"

// namePages are the code pages of names that pageLabels does not spell.
var namePages = map[string]int{
	"gbk": 936, "euc-kr": 949, "ibm866": 866, "cp866": 866, "windows-31j": 932, "utf-7": 65000,
	"utf-16le": 1200, "utf-16be": 1201, "utf-32le": 12000, "utf-32be": 12001, "johab": 1361,
	"hz-gb-2312": 52936, "us-ascii": 20127, "iso-8859-1": 28591, "iso-2022-kr": 50225,
	"iso-2022-jp": 50220,
}

// CodePage returns the Windows code page number of the charset, or 0 when it
// has none.
func (e Encoding) CodePage() int {
	switch {
	case e == UTF8:
		return 65001
	case e.method == mDOS || e.method == mISO2022 && e.page > 0:
		return int(e.page)
	}
	if n, ok := namePages[e.name]; ok {
		return n
	}
	for n := 1250; n <= 1258; n++ {
		if e.name == "windows-"+strconv.Itoa(n) {
			return n
		}
	}
	// Several pages never share a label, so map order cannot matter.
	for n, label := range pageLabels {
		if e.name == label {
			return n
		}
	}
	return 0
}
