package wordexport

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode"
)

const (
	dataFlow       = "data-flow"
	infrastructure = "infrastructure"
	maxPNG         = 8 << 20
)

type diagram struct {
	id      string
	source  string
	image   []byte
	caption string
	used    bool
}

type diagramApproval struct {
	SourceSHA256 string `json:"source_sha256"`
	ImageSHA256  string `json:"image_sha256"`
	Caption      string `json:"caption"`
}

func loadDiagrams(root *os.Root) ([]*diagram, error) {
	var diagrams []*diagram
	for _, id := range []string{dataFlow, infrastructure} {
		stem := "diagrams/" + id
		if id == infrastructure {
			present := false
			for _, extension := range []string{".json", ".mmd", ".png"} {
				_, err := root.Lstat(stem + extension)
				if err == nil {
					present = true
				} else if !errors.Is(err, fs.ErrNotExist) {
					return nil, fmt.Errorf("inspect %s diagram: %w", id, err)
				}
			}
			if !present {
				continue
			}
		}

		asset, err := loadDiagram(root, id, stem)
		if err != nil {
			return nil, fmt.Errorf("approved %s diagram: %w", id, err)
		}
		diagrams = append(diagrams, asset)
	}
	return diagrams, nil
}

func loadDiagram(root *os.Root, id, stem string) (*diagram, error) {
	approvalBytes, err := readFile(root, stem+".json", 4<<10)
	if err != nil {
		return nil, err
	}
	var approval diagramApproval
	decoder := json.NewDecoder(bytes.NewReader(approvalBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&approval); err != nil {
		return nil, fmt.Errorf("read %s.json: %w", stem, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s.json must contain a single approval object", stem)
	}
	if caption := strings.TrimSpace(approval.Caption); caption == "" || len(caption) > 512 ||
		strings.ContainsFunc(caption, unicode.IsControl) {
		return nil, fmt.Errorf("%s.json needs a nonempty single-line caption", stem)
	}
	source, err := readFile(root, stem+".mmd", maxMarkdown)
	if err != nil {
		return nil, err
	}
	if approval.SourceSHA256 != fmt.Sprintf("%x", sha256.Sum256(source)) {
		return nil, fmt.Errorf("%s.mmd is stale or unapproved (source SHA-256 mismatch)", stem)
	}
	body := normalizeMermaid(string(source))
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("%s.mmd is empty", stem)
	}
	image, err := readFile(root, stem+".png", maxPNG)
	if err != nil {
		return nil, err
	}
	if approval.ImageSHA256 != fmt.Sprintf("%x", sha256.Sum256(image)) {
		return nil, fmt.Errorf("%s.png is stale or unapproved (image SHA-256 mismatch)", stem)
	}
	config, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil {
		return nil, fmt.Errorf("%s.png is not a valid PNG: %w", stem, err)
	}
	if config.Height > 8192 || config.Width > 8192 || config.Height*config.Width > 16_000_000 {
		return nil, fmt.Errorf("%s.png exceeds the approved image size limit", stem)
	}
	if _, err := png.Decode(bytes.NewReader(image)); err != nil {
		return nil, fmt.Errorf("%s.png is not a valid PNG: %w", stem, err)
	}
	return &diagram{id: id, source: body, image: image, caption: strings.TrimSpace(approval.Caption)}, nil
}

func normalizeMermaid(body string) string {
	return strings.TrimSuffix(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
}

func (d *diagram) imageURI() string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(d.image)
}
