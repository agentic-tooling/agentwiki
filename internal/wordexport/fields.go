package wordexport

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var dirtyFieldAttribute = regexp.MustCompile(`\s+[\w.-]+:dirty\s*=\s*(?:"[^"]*"|'[^']*')`)

func (pkg wordPackage) disableAutomaticFieldUpdates() error {
	for name, content := range pkg {
		if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		manual, err := makeFieldsManual(content)
		if err != nil {
			return fmt.Errorf("make Word fields manual in %s: %w", name, err)
		}
		pkg[name] = manual
	}
	return nil
}

func makeFieldsManual(content []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(content))
	var result bytes.Buffer
	var copied int64
	for {
		start := decoder.InputOffset()
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if copied == 0 {
				return content, nil
			}
			result.Write(content[copied:])
			return result.Bytes(), nil
		}
		if err != nil {
			return nil, err
		}
		element, ok := token.(xml.StartElement)
		if !ok || element.Name.Space != wordNS {
			continue
		}
		switch element.Name.Local {
		case "updateFields":
			if err := decoder.Skip(); err != nil {
				return nil, err
			}
			result.Write(content[copied:start])
		case "fldSimple", "fldChar":
			if wordAttribute(element, "dirty") == "" {
				continue
			}
			result.Write(content[copied:start])
			result.Write(dirtyFieldAttribute.ReplaceAll(content[start:decoder.InputOffset()], nil))
		default:
			continue
		}
		copied = decoder.InputOffset()
	}
}

// Word fields can request resources without creating package relationships.
// Only local layout, document property, and cross-reference fields are needed here.
func wordFields(part []byte) (hasPage bool, err error) {
	type field struct {
		instructions strings.Builder
		separated    bool
	}
	var complexFields []*field
	decoder := xml.NewDecoder(bytes.NewReader(part))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if len(complexFields) > 0 {
				return false, errors.New("unterminated Word field")
			}
			return hasPage, nil
		}
		if err != nil {
			return false, err
		}
		element, ok := token.(xml.StartElement)
		if !ok || element.Name.Space != wordNS {
			continue
		}
		switch element.Name.Local {
		case "altChunk", "attachedTemplate", "object", "control":
			return false, fmt.Errorf("unsupported Word element %s", element.Name.Local)
		case "fldSimple":
			page, err := checkField(wordAttribute(element, "instr"))
			if err != nil {
				return false, err
			}
			hasPage = hasPage || page
		case "instrText":
			if len(complexFields) == 0 || complexFields[len(complexFields)-1].separated {
				return false, errors.New("unexpected Word field instruction")
			}
			var text string
			if err := decoder.DecodeElement(&text, &element); err != nil {
				return false, err
			}
			complexFields[len(complexFields)-1].instructions.WriteString(text)
		case "fldChar":
			switch wordAttribute(element, "fldCharType") {
			case "begin":
				complexFields = append(complexFields, &field{})
			case "separate", "end":
				if len(complexFields) == 0 {
					return false, errors.New("unexpected Word field delimiter")
				}
				current := complexFields[len(complexFields)-1]
				if !current.separated {
					page, err := checkField(current.instructions.String())
					if err != nil {
						return false, err
					}
					hasPage = hasPage || page
				}
				if wordAttribute(element, "fldCharType") == "end" {
					complexFields = complexFields[:len(complexFields)-1]
				} else {
					current.separated = true
				}
			}
		}
	}
}

func checkField(instructions string) (bool, error) {
	tokens := strings.Fields(instructions)
	if len(tokens) == 0 {
		return false, errors.New("empty Word field")
	}
	switch strings.ToUpper(tokens[0]) {
	case "PAGE":
		return true, nil
	case "TOC", "PAGEREF", "REF", "SEQ", "STYLEREF", "NUMPAGES", "SECTION", "SECTIONPAGES",
		"TITLE", "SUBJECT", "AUTHOR", "DATE", "CREATEDATE", "SAVEDATE", "DOCPROPERTY":
		return false, nil
	default:
		return false, fmt.Errorf("unsupported Word field %q", tokens[0])
	}
}

func wordAttribute(element xml.StartElement, name string) string {
	for _, attribute := range element.Attr {
		if attribute.Name.Space == wordNS && attribute.Name.Local == name {
			return attribute.Value
		}
	}
	return ""
}

func (pkg wordPackage) ensurePageField(part string) error {
	content := pkg[part]
	hasPage, err := wordFields(content)
	if err != nil {
		return err
	}
	if hasPage {
		return nil
	}
	decoder := xml.NewDecoder(bytes.NewReader(content))
	depth := 0
	for {
		offset := decoder.InputOffset()
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("read Word footer %s: %w", part, err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 && element.Name == (xml.Name{Space: wordNS, Local: "ftr"}) {
				if offset == decoder.InputOffset() {
					return fmt.Errorf("footer %s must have a body", part)
				}
				pkg[part] = bytes.Join([][]byte{content[:offset], []byte(footerParagraph), content[offset:]}, nil)
				return nil
			}
		}
	}
}
