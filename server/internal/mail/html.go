package mail

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// logoPNG is the brand's dark-background wordmark on the header colour. It
// travels inside the message, so opening an email contacts no server.
//
//go:embed logo.png
var logoPNG []byte

const (
	portalHost = "portal.devantler.tech"
	siteHost   = "devantler.tech"
	fonts      = "Inter,-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"
	// longText is the size from which a section, such as the complete terms,
	// is set in smaller type with less markup per paragraph.
	longText = 4000
)

// textPart is one quoted-printable UTF-8 entity with its own content headers.
func textPart(contentType, body string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "Content-Type: %s; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", contentType)
	b.Write(quoted(body))
	b.WriteString("\r\n")
	return b.Bytes()
}

func quoted(body string) []byte {
	var b bytes.Buffer
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	_ = qp.Close()
	return b.Bytes()
}

// brandedPart carries the exact plain text and a designed HTML view of the same
// text. The HTML is derived when the email is sent, so stored messages and
// their digests stay plain text and messages queued earlier get the design too.
func brandedPart(m Message) []byte {
	var related bytes.Buffer
	inner := multipart.NewWriter(&related)
	addPart(inner, "text/html; charset=UTF-8", "quoted-printable", nil, quoted(brandedHTML(m.Subject, m.Body)))
	addPart(inner, "image/png", "base64", textproto.MIMEHeader{
		"Content-Id": {"<logo@devantler.tech>"}, "Content-Disposition": {`inline; filename="devantler-tech.png"`},
	}, wrapped(logoPNG))
	_ = inner.Close()

	var parts bytes.Buffer
	outer := multipart.NewWriter(&parts)
	addPart(outer, "text/plain; charset=UTF-8", "quoted-printable", nil, quoted(m.Body))
	addPart(outer, `multipart/related; type="text/html"; boundary=`+inner.Boundary(), "", nil, related.Bytes())
	_ = outer.Close()

	return append([]byte("Content-Type: multipart/alternative; boundary="+outer.Boundary()+"\r\n\r\n"), parts.Bytes()...)
}

// withAttachment adds the file after the message content, which starts with its
// own Content-Type header.
func withAttachment(file *Attachment, content []byte) []byte {
	if file == nil {
		return content
	}
	header, body, _ := bytes.Cut(content, []byte("\r\n\r\n"))
	contentType, _ := bytes.CutPrefix(header, []byte("Content-Type: "))
	var parts bytes.Buffer
	w := multipart.NewWriter(&parts)
	addPart(w, string(contentType), "", nil, body)
	addPart(w, file.ContentType, "base64", textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf("attachment; filename=%q", file.Name)},
	}, wrapped(file.Data))
	_ = w.Close()
	return append([]byte("Content-Type: multipart/mixed; boundary="+w.Boundary()+"\r\n\r\n"), parts.Bytes()...)
}

// addPart writes to a buffer, which cannot fail.
func addPart(w *multipart.Writer, contentType, encoding string, header textproto.MIMEHeader, body []byte) {
	if header == nil {
		header = textproto.MIMEHeader{}
	}
	header.Set("Content-Type", contentType)
	if encoding != "" {
		header.Set("Content-Transfer-Encoding", encoding)
	}
	part, _ := w.CreatePart(header)
	_, _ = part.Write(body)
}

func wrapped(data []byte) []byte {
	encoded := base64.StdEncoding.EncodeToString(data)
	var b bytes.Buffer
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded)
	return b.Bytes()
}

// danishSubjects are the opening words of the portal's Danish subjects. They
// only choose the language of the document and its button.
var danishSubjects = map[string]bool{
	"Ordrebekræftelse": true, "Kvittering": true, "Din": true, "Dine": true, "Dit": true, "Vi": true,
	"Beslutning": true, "Begrundelse": true, "Bekræftelse": true, "Ny": true, "Et": true, "En": true, "Om": true,
}

// Styles are inline, because some clients drop the style element. That element
// adds only the dark colors and the phone spacing.
const htmlHead = `<!doctype html>
<html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"><title>%s</title>
<style>:root{color-scheme:light dark;supported-color-schemes:light dark}
@media(max-width:480px){.pad{padding-left:22px!important;padding-right:22px!important}.edge{padding:0!important}.edge td{border-radius:0!important}.edge .button{border-radius:8px!important}.title{font-size:23px!important}.row td{display:block!important;width:auto!important;padding-right:0!important}.row td+td{border-top:0!important;padding-top:0!important}}
@media(prefers-color-scheme:dark){.canvas{background:#080d0b!important}.paper{background:#101a15!important;border-color:#314539!important}.ink{color:#eef6f0!important}.muted{color:#b1c1b6!important}.line{border-color:#314539!important}.accent{color:#39ff14!important}.button{background:#39ff14!important}.button a{color:#08220d!important}}
</style></head>
<body class="canvas" style="margin:0;padding:0;background:#f6faf7">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" class="canvas" style="background:#f6faf7"><tr><td class="edge" align="center" style="padding:32px 12px">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="max-width:600px;font-family:` + fonts + `">
<tr><td class="pad" bgcolor="#0a0d0b" style="padding:28px 36px 32px;background:#0a0d0b linear-gradient(120deg,#0a0d0b 62%%,#0f3a1a);border-top:4px solid #39ff14;border-radius:12px 12px 0 0">
<img src="cid:logo@devantler.tech" width="191" height="36" alt="Devantler Tech" style="display:block;border:0;color:#f1f5f1;font-size:18px">
<h1 class="title" style="margin:28px 0 0;color:#ffffff;font-size:27px;line-height:1.25;font-weight:700;letter-spacing:-.3px">%s</h1></td></tr>
<tr><td class="pad paper ink" style="padding:28px 36px 32px;background:#ffffff;border:1px solid #d5e3d9;border-top:0;border-radius:0 0 12px 12px;color:#152b1c;font-size:16px;line-height:1.6">
`

const htmlFoot = `</td></tr>
<tr><td class="pad muted" align="center" style="padding:20px 36px;color:#53655a;font-size:13px;line-height:1.5">Devantler Tech · <a class="accent" href="https://devantler.tech/" style="color:#146a34">devantler.tech</a></td></tr>
</table></td></tr></table></body></html>
`

// brandedHTML lays out the plain text without adding, dropping or reordering a
// word of it. It recognizes the few shapes the portal's own templates use: a
// heading underlined with dashes, "Label: value" lines and a portal link on a
// line of its own. All text is escaped, so customer text stays text.
func brandedHTML(subject, body string) string {
	first, _, _ := strings.Cut(subject, " ")
	lang, open := "en", "Open the portal"
	if danishSubjects[first] {
		lang, open = "da", "Åbn portalen"
	}
	title := html.EscapeString(subject)
	v := &view{open: open}
	fmt.Fprintf(&v.out, htmlHead, lang, title, title)
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], " \t")
		switch {
		case line == "":
			v.flush()
		case i+1 < len(lines) && underline(lines[i+1]) && len(v.block) == 0:
			i++
			v.heading(line, sectionSize(lines[i+1:]))
		case !v.linked && ownURL(line, portalHost):
			v.flush()
			v.button(line)
			v.compact = v.compact || sectionSize(lines[i+1:]) > longText
		default:
			v.block = append(v.block, line)
		}
	}
	v.flush()
	return v.out.String() + htmlFoot
}

func underline(line string) bool {
	return len(line) >= 3 && strings.Trim(line, "-") == ""
}

// sectionSize counts the text before the next underlined heading.
func sectionSize(lines []string) (size int) {
	for i, line := range lines {
		if i+1 < len(lines) && line != "" && underline(lines[i+1]) {
			break
		}
		size += utf8.RuneCountInString(line)
	}
	return size
}

func ownURL(text string, hosts ...string) bool {
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsFunc(text, unicode.IsSpace) {
		return false
	}
	for _, host := range hosts {
		if u.Host == host {
			return true
		}
	}
	return false
}

// view collects one block of lines at a time and writes it as HTML.
type view struct {
	out             strings.Builder
	open            string
	block           []string
	linked, compact bool
	blocks          int
}

func (v *view) heading(text string, size int) {
	v.compact = size > longText
	fmt.Fprintf(&v.out, `<h2 class="line accent" style="margin:28px 0 8px;padding-top:24px;border-top:1px solid #d5e3d9;color:#146a34;font-size:18px;line-height:1.3">%s</h2>`+"\n", html.EscapeString(text))
	v.blocks++
}

func (v *view) button(link string) {
	v.linked = true
	link = html.EscapeString(link)
	fmt.Fprintf(&v.out, `<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:22px 0 10px"><tr><td class="button" bgcolor="#15803d" style="background:#15803d;border-radius:8px"><a href="%s" style="display:inline-block;padding:14px 28px;color:#ffffff;font-size:16px;font-weight:700;text-decoration:none">%s</a></td></tr></table>
<p class="muted" style="margin:0 0 20px;color:#53655a;font-size:13px;line-height:1.5;word-break:break-all">%s</p>
`, link, v.open, link)
	v.blocks++
}

// flush writes the collected lines: runs of "Label: value" as rows and the
// other lines as paragraphs.
func (v *view) flush() {
	lines := v.block
	v.block = nil
	if len(lines) == 0 {
		return
	}
	defer func() { v.blocks++ }()
	if v.compact {
		v.out.WriteString(`<p style="margin:0 0 9px;font-size:13px;line-height:1.5">` + joined(lines) + "</p>\n")
		return
	}
	for start := 0; start < len(lines); {
		end := start
		_, _, fact := labelled(lines[start])
		for end < len(lines) {
			_, _, same := labelled(lines[end])
			// An indented line continues the row above it.
			if same != fact && (!fact || !strings.HasPrefix(lines[end], "  ")) {
				break
			}
			end++
		}
		if fact {
			v.rows(lines[start:end])
		} else {
			style := "margin:0 0 16px"
			if v.blocks == 0 && start == 0 {
				style = "margin:0 0 18px;font-size:18px;line-height:1.5"
			}
			v.out.WriteString(`<p style="` + style + `">` + joined(lines[start:end]) + "</p>\n")
		}
		start = end
	}
}

// joined escapes the lines and marks a line that only introduces the next ones.
func joined(lines []string) string {
	escaped := make([]string, len(lines))
	for i, line := range lines {
		escaped[i] = html.EscapeString(line)
		if _, _, ok := labelled(line + " x"); ok && strings.HasSuffix(line, ":") {
			escaped[i] = "<strong>" + escaped[i] + "</strong>"
		}
	}
	return strings.Join(escaped, "<br>\n")
}

func (v *view) rows(lines []string) {
	v.out.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 18px;font-size:15px;line-height:1.5">` + "\n")
	border := "0"
	for i := 0; i < len(lines); {
		label, value, _ := labelled(lines[i])
		cell := html.EscapeString(value)
		if ownURL(value, siteHost, portalHost) {
			cell = `<a class="accent" href="` + cell + `" style="color:#146a34">` + cell + `</a>`
		}
		for i++; i < len(lines) && strings.HasPrefix(lines[i], "  "); i++ {
			cell += `<br><span class="muted" style="color:#53655a;font-size:13px">` + html.EscapeString(strings.TrimSpace(lines[i])) + `</span>`
		}
		fmt.Fprintf(&v.out, `<tr class="row"><td class="muted line" width="34%%" valign="top" style="padding:9px 14px 9px 0;border-top:%s;color:#53655a">%s:</td> <td class="line" valign="top" style="padding:9px 0;border-top:%s;font-weight:600;word-break:break-word">%s</td></tr>`+"\n",
			border, html.EscapeString(label), border, cell)
		border = "1px solid #d5e3d9"
	}
	v.out.WriteString("</table>\n")
}

// labelled splits a short "Label: value" line. Sentences with a colon stay text.
func labelled(line string) (label, value string, ok bool) {
	label, value, ok = strings.Cut(line, ": ")
	first, _ := utf8.DecodeRuneInString(label)
	if !ok || value == "" || !unicode.IsUpper(first) || utf8.RuneCountInString(label) > 48 ||
		len(strings.Fields(label)) > 5 || strings.ContainsAny(label, ".,;?!\"") {
		return "", "", false
	}
	return label, value, true
}
