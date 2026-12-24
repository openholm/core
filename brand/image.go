package brand

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image/png"
	"io"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/image/webp"
)

// Size limits of a decoded brand image.
const (
	MaxLogo    = 100 << 10
	MaxFavicon = 32 << 10
)

// Types a logo and a favicon may have.
var (
	LogoTypes    = []string{"image/png", "image/webp", "image/svg+xml"}
	FaviconTypes = []string{"image/png", "image/svg+xml"}
)

var typeNames = map[string]string{"image/png": "PNG", "image/webp": "WebP", "image/svg+xml": "SVG"}

const svgNamespace = "http://www.w3.org/2000/svg"

// splitDataURL returns the media type (parameters dropped, lower-cased) and the base64 payload of a data URL
// with all white space removed.
func splitDataURL(dataURL string) (mime, payload string, err error) {
	if len(dataURL) < 5 || !strings.EqualFold(dataURL[:5], "data:") {
		return "", "", errors.New("not a data URL")
	}
	head, payload, ok := strings.Cut(dataURL[5:], ",")
	if !ok {
		return "", "", errors.New("not a data URL")
	}
	parts := strings.Split(head, ";")
	if len(parts) < 2 || !strings.EqualFold(strings.TrimSpace(parts[len(parts)-1]), "base64") {
		return "", "", errors.New("the data URL is not base64")
	}
	mime = strings.ToLower(strings.TrimSpace(parts[0]))
	if mime == "" {
		return "", "", errors.New("the data URL has no media type")
	}
	payload = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, payload)
	return mime, payload, nil
}

// DecodeImage splits a base64 data URL into its media type and bytes. White space inside the base64 is ignored
// and media-type parameters (";charset=utf-8") are dropped.
func DecodeImage(dataURL string) (mime string, data []byte, err error) {
	mime, payload, err := splitDataURL(dataURL)
	if err != nil {
		return "", nil, err
	}
	data, err = base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, errors.New("the image is not valid base64")
	}
	return mime, data, nil
}

// CheckImage validates a brand image setting value ({"data": "<data URL>"}) and returns "" when it is fine,
// else a message for the field. Only the listed media types pass, and the decoded bytes may not exceed
// maxBytes. A raster must decode to a size; an SVG must parse as XML with an svg root.
func CheckImage(v any, maxBytes int, mimes []string) string {
	obj, ok := v.(map[string]any)
	if !ok {
		return "The image must be an object with a data URL"
	}
	url, ok := obj["data"].(string)
	if !ok {
		return "The image must be an object with a data URL"
	}
	mime, payload, err := splitDataURL(url)
	if err != nil {
		return "The image must be a base64 data URL: " + err.Error()
	}
	// Refuse an oversized payload before allocating the decoded bytes.
	if len(payload) > maxBytes*4/3+4 {
		return fmt.Sprintf("The image is over the limit of %s", size(maxBytes))
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "The image must be a base64 data URL: the image is not valid base64"
	}
	if !slices.Contains(mimes, mime) {
		names := make([]string, len(mimes))
		for i, m := range mimes {
			names[i] = typeNames[m]
		}
		return "The image must be " + joinOr(names)
	}
	if len(data) > maxBytes {
		return fmt.Sprintf("The image is %s, over the limit of %s", size(len(data)), size(maxBytes))
	}
	switch mime {
	case "image/png":
		if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width == 0 || cfg.Height == 0 {
			return "The file is not a valid PNG image"
		}
	case "image/webp":
		if cfg, err := webp.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width == 0 || cfg.Height == 0 {
			return "The file is not a valid WebP image"
		}
	case "image/svg+xml":
		if !validSVG(data) {
			return "The file is not a valid SVG image"
		}
	}
	return ""
}

// validSVG reports whether data is well-formed XML whose root element is svg.
func validSVG(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	root := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return root
		}
		if err != nil {
			return false
		}
		if se, ok := tok.(xml.StartElement); ok && !root {
			if se.Name.Local != "svg" || (se.Name.Space != "" && se.Name.Space != svgNamespace) {
				return false
			}
			root = true
		}
	}
}

func joinOr(names []string) string {
	switch len(names) {
	case 0:
		return "an image"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func size(n int) string {
	if n >= 1<<10 && n%(1<<10) == 0 {
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}
