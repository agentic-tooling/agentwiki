package wordexport

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

type reviewParagraph struct {
	start       int64
	style       string
	bookmark    string
	text        strings.Builder
	instruction strings.Builder
}

type contentsEntry struct {
	level    string
	bookmark string
	text     string
}

// cacheContents puts the reviewed headings in Pandoc's native Word TOC field.
// The cached result contains links. Word can calculate page numbers when refreshed.
func (pkg wordPackage) cacheContents() error {
	document := pkg[documentPart]
	decoder := xml.NewDecoder(bytes.NewReader(document))
	var paragraph *reviewParagraph
	var entries []contentsEntry
	var fieldStart, fieldEnd int64
	var instructions string
	for {
		offset := decoder.InputOffset()
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read Word contents and headings: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			if element.Name.Space != wordNS {
				continue
			}
			if element.Name.Local == "p" {
				paragraph = &reviewParagraph{start: offset}
			}
			if paragraph != nil {
				if err := paragraph.read(decoder, element); err != nil {
					return err
				}
			}
		case xml.EndElement:
			if paragraph == nil || element.Name != (xml.Name{Space: wordNS, Local: "p"}) {
				continue
			}
			if instruction := strings.TrimSpace(paragraph.instruction.String()); strings.HasPrefix(instruction, "TOC ") {
				fieldStart, fieldEnd = paragraph.start, decoder.InputOffset()
				instructions = instruction
			}
			if entry, ok := paragraph.contentsEntry(); ok {
				entries = append(entries, entry)
			}
			paragraph = nil
		}
	}
	if fieldEnd == 0 {
		return errors.New("exported Word document is missing its native table of contents field")
	}
	result := renderContents(entries, instructions)
	pkg[documentPart] = bytes.Join([][]byte{document[:fieldStart], result, document[fieldEnd:]}, nil)
	pkg.addContentsStyles()
	return nil
}

func (p *reviewParagraph) read(decoder *xml.Decoder, element xml.StartElement) error {
	switch element.Name.Local {
	case "pStyle":
		p.style = wordAttribute(element, "val")
	case "bookmarkStart":
		if p.bookmark == "" {
			p.bookmark = wordAttribute(element, "name")
		}
	case "tab", "br":
		p.text.WriteByte(' ')
	case "instrText", "t":
		var text string
		if err := decoder.DecodeElement(&text, &element); err != nil {
			return fmt.Errorf("read Word contents entry: %w", err)
		}
		if element.Name.Local == "instrText" {
			p.instruction.WriteString(text)
		} else {
			p.text.WriteString(text)
		}
	}
	return nil
}

func (p *reviewParagraph) contentsEntry() (contentsEntry, bool) {
	switch p.style {
	case "Heading1", "Heading2", "Heading3":
		text := strings.TrimSpace(p.text.String())
		return contentsEntry{level: p.style[len("Heading"):], bookmark: p.bookmark, text: text},
			p.bookmark != "" && text != ""
	default:
		return contentsEntry{}, false
	}
}

func renderContents(entries []contentsEntry, instruction string) []byte {
	var contents bytes.Buffer
	start := `<w:r><w:fldChar w:fldCharType="begin"/><w:instrText xml:space="preserve"> `
	end := `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	var field bytes.Buffer
	field.WriteString(start)
	// The input strings are already validated XML character data.
	_ = xml.EscapeText(&field, []byte(instruction))
	field.WriteString(` </w:instrText><w:fldChar w:fldCharType="separate"/></w:r>`)
	if len(entries) == 0 {
		return bytes.Join([][]byte{[]byte("<w:p>"), field.Bytes(), []byte(end + "</w:p>")}, nil)
	}
	for index, entry := range entries {
		contents.WriteString(`<w:p><w:pPr><w:pStyle w:val="TOC` + entry.level + `"/></w:pPr>`)
		if index == 0 {
			contents.Write(field.Bytes())
		}
		contents.WriteString(`<w:hyperlink w:anchor="`)
		_ = xml.EscapeText(&contents, []byte(entry.bookmark))
		contents.WriteString(`"><w:r><w:rPr><w:rStyle w:val="Hyperlink"/></w:rPr><w:t xml:space="preserve">`)
		_ = xml.EscapeText(&contents, []byte(entry.text))
		contents.WriteString("</w:t></w:r></w:hyperlink>")
		if index == len(entries)-1 {
			contents.WriteString(end)
		}
		contents.WriteString("</w:p>")
	}
	return contents.Bytes()
}

func (pkg wordPackage) addContentsStyles() {
	styles := pkg[stylesPart]
	var missing strings.Builder
	for level, indent := range []int{0, 360, 720} {
		if bytes.Contains(styles, []byte(fmt.Sprintf(`w:styleId="TOC%d"`, level+1))) {
			continue
		}
		fmt.Fprintf(&missing, `<w:style w:type="paragraph" w:styleId="TOC%d">`+
			`<w:name w:val="toc %d"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:unhideWhenUsed/>`+
			`<w:pPr><w:spacing w:before="0" w:after="70"/><w:ind w:left="%d"/></w:pPr></w:style>`,
			level+1, level+1, indent)
	}
	pkg[stylesPart] = bytes.Replace(styles, []byte("</w:styles>"), []byte(missing.String()+"</w:styles>"), 1)
}
