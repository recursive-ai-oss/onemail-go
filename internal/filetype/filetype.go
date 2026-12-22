// Package filetype guesses a media type from a file name.
package filetype

import "strings"

// extensionTypes names the types guessed from a file name. It is fixed, with no
// look-up in the operating system, so that every platform answers alike.
var extensionTypes = map[string]string{
	"doc":  "application/msword",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xls":  "application/vnd.ms-excel",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"ppt":  "application/vnd.ms-powerpoint",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"odt":  "application/vnd.oasis.opendocument.text",
	"ods":  "application/vnd.oasis.opendocument.spreadsheet",
	"odp":  "application/vnd.oasis.opendocument.presentation",
	"pdf":  "application/pdf",
	"rtf":  "application/rtf",
	"txt":  "text/plain",
	"csv":  "text/csv",
	"htm":  "text/html",
	"html": "text/html",
	"json": "application/json",
	"xml":  "application/xml",
	"ics":  "text/calendar",
	"vcf":  "text/vcard",
	"eml":  "message/rfc822",
	"msg":  "application/vnd.ms-outlook",
	"bmp":  "image/bmp",
	"gif":  "image/gif",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"svg":  "image/svg+xml",
	"tif":  "image/tiff",
	"tiff": "image/tiff",
	"webp": "image/webp",
	"mp3":  "audio/mpeg",
	"m4a":  "audio/mp4",
	"wav":  "audio/wav",
	"mp4":  "video/mp4",
	"mov":  "video/quicktime",
	"zip":  "application/zip",
	"gz":   "application/gzip",
	"7z":   "application/x-7z-compressed",
}

// ByName returns the type for the extension of a file name, or "".
func ByName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	i := strings.LastIndexByte(name, '.')
	if i < 0 || len(name)-i > 6 {
		return ""
	}
	return extensionTypes[strings.ToLower(name[i+1:])]
}
