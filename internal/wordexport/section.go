package wordexport

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

type pageReference struct {
	kind    string
	variant string
	id      string
}

type pageSection struct {
	startTagEnd  int64
	afterHeaders int64
	selfClosing  bool
	references   []pageReference
}

func readPageSection(document []byte) (pageSection, error) {
	decoder := xml.NewDecoder(bytes.NewReader(document))
	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return pageSection{}, errors.New("missing Word section properties")
		}
		if err != nil {
			return pageSection{}, fmt.Errorf("read Word section properties: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			depth++
			// Pandoc writes the document's final section under w:document/w:body.
			if depth == 3 && element.Name == (xml.Name{Space: wordNS, Local: "sectPr"}) {
				return readSectionReferences(decoder)
			}
		case xml.EndElement:
			depth--
		}
	}
}

func readSectionReferences(decoder *xml.Decoder) (pageSection, error) {
	start := decoder.InputOffset()
	section := pageSection{startTagEnd: start, afterHeaders: start}
	for {
		token, err := decoder.Token()
		if err != nil {
			return pageSection{}, fmt.Errorf("read Word section references: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			if err := decoder.Skip(); err != nil {
				return pageSection{}, fmt.Errorf("read Word section properties: %w", err)
			}
			if element.Name.Space == wordNS &&
				(element.Name.Local == "headerReference" || element.Name.Local == "footerReference") {
				section.references = append(section.references, pageReference{
					kind:    strings.TrimSuffix(element.Name.Local, "Reference"),
					variant: wordAttribute(element, "type"),
					id:      relationshipID(element),
				})
			}
			if element.Name == (xml.Name{Space: wordNS, Local: "headerReference"}) {
				section.afterHeaders = decoder.InputOffset()
			}
		case xml.EndElement:
			section.selfClosing = start == decoder.InputOffset()
			return section, nil
		}
	}
}

func relationshipID(element xml.StartElement) string {
	for _, attribute := range element.Attr {
		if attribute.Name == (xml.Name{Space: strings.TrimSuffix(officeRels, "/"), Local: "id"}) {
			return attribute.Value
		}
	}
	return ""
}
