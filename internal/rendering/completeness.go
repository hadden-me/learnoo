package rendering

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Pre-submission completeness check codes (issue #59).
// Shared with web/studio/src/schema/completeness.ts and tested against
// web/studio/test/contract/completeness.json.
const (
	CheckObjectiveEmpty          = "objective_empty"
	CheckExerciseMissingSolution = "exercise_missing_solution"
	CheckImageAltEmpty           = "image_alt_empty"
	CheckImageAltFilename        = "image_alt_filename"
	CheckMathEmpty               = "math_empty"
	CheckMathUntrusted           = "math_untrusted"
	CheckMathInvalid             = "math_invalid"
)

// SubmissionCheck is one blocking pre-submission completeness problem.
type SubmissionCheck struct {
	BlockPath string `json:"blockPath"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// filenameExtPattern matches a single file-like token ending with a common
// image file extension (ASCII, case-insensitive). Matches completeness.ts.
var filenameExtPattern = regexp.MustCompile(`(?i)^[A-Za-z0-9._/\\-]+\.(png|jpe?g|webp|gif|svg|heic|heif|bmp|tiff?|avif)$`)

// cameraNamePattern matches default camera or screenshot names without an
// extension (for example IMG_1234, DSC0042, Screenshot_2026).
var cameraNamePattern = regexp.MustCompile(`(?i)^(img|image|dsc|pxl|screenshot|capture|photo|scan|pic)[_-]?[0-9]+$`)

// untrustedTeXCommands lists KaTeX commands refused when trust: false is set
// (internal/rendering/static/math.js).
var untrustedTeXCommands = map[string]bool{
	"href":            true,
	"url":             true,
	"htmlId":          true,
	"htmlClass":       true,
	"htmlStyle":       true,
	"htmlData":        true,
	"includegraphics": true,
}

// CheckSubmissionCompleteness runs the pre-submission completeness checks on
// doc and returns every failing check in deterministic document order
// (objective first, then pre-order traversal of blocks). Valid drafts may fail
// these checks; only submission rejects them.
func CheckSubmissionCompleteness(doc Document) []SubmissionCheck {
	var checks []SubmissionCheck
	if blankText.MatchString(doc.Objective) {
		checks = append(checks, SubmissionCheck{
			BlockPath: "objective",
			Code:      CheckObjectiveEmpty,
			Message:   "The lesson objective is empty.",
		})
	}
	var walk func(nodes []Node, prefix string)
	walk = func(nodes []Node, prefix string) {
		for i, n := range nodes {
			var path string
			if prefix == "" {
				path = fmt.Sprintf("blocks[%d]", i)
			} else {
				path = fmt.Sprintf("%s.children[%d]", prefix, i)
			}
			switch n.Type {
			case "exercise":
				hasSolution := false
				for _, ch := range n.Children {
					if ch.Type == "solution" {
						hasSolution = true
						break
					}
				}
				if !hasSolution {
					checks = append(checks, SubmissionCheck{
						BlockPath: path,
						Code:      CheckExerciseMissingSolution,
						Message:   "This exercise has no solution.",
					})
				}
			case "image":
				if blankText.MatchString(n.Alt) {
					checks = append(checks, SubmissionCheck{
						BlockPath: path,
						Code:      CheckImageAltEmpty,
						Message:   "This image has no alternative text.",
					})
				} else if isFilenameAlt(n.Alt, n.Src) {
					checks = append(checks, SubmissionCheck{
						BlockPath: path,
						Code:      CheckImageAltFilename,
						Message:   "Image alternative text must describe the image, not repeat a file name.",
					})
				}
			case "math", "displayMath":
				if code, msg := checkTeX(n.Text); code != "" {
					checks = append(checks, SubmissionCheck{
						BlockPath: path,
						Code:      code,
						Message:   msg,
					})
				}
			}
			if len(n.Children) > 0 {
				walk(n.Children, path)
			}
		}
	}
	walk(doc.Blocks, "")
	return checks
}

// trimBlank strips leading and trailing characters matched by blankText so Go
// and JavaScript trim identically across all Unicode whitespace code points.
func trimBlank(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if !isBlankRune(r) {
			break
		}
		s = s[size:]
	}
	for len(s) > 0 {
		r, size := utf8.DecodeLastRuneInString(s)
		if !isBlankRune(r) {
			break
		}
		s = s[:len(s)-size]
	}
	return s
}

func isBlankRune(r rune) bool {
	switch {
	case r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ':
		return true
	case r == 0x85 || r == 0xA0 || r == 0x1680 || r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000 || r == 0xFEFF:
		return true
	case r >= 0x2000 && r <= 0x200A:
		return true
	default:
		return false
	}
}

func isFilenameAlt(alt, src string) bool {
	trimmed := trimBlank(alt)
	if trimmed == "" {
		return false
	}
	trimmedSrc := trimBlank(src)
	if trimmedSrc != "" && strings.EqualFold(trimmed, trimmedSrc) {
		return true
	}
	return filenameExtPattern.MatchString(trimmed) || cameraNamePattern.MatchString(trimmed)
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// checkTeX performs deterministic, dependency-free TeX checks shared with
// web/studio: non-blank source, disallowed untrusted KaTeX commands, balanced
// group braces, no trailing lone backslash, and balanced \begin/\end
// environments. Full KaTeX parsing in Studio can complement this once #53 lands.
func checkTeX(src string) (code, msg string) {
	if blankText.MatchString(src) {
		return CheckMathEmpty, "This formula is empty."
	}
	braceDepth := 0
	var envStack []string
	untrusted := false
	invalid := false

	for i := 0; i < len(src); {
		b := src[i]
		if b == '%' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if b == '\\' {
			if i+1 >= len(src) {
				invalid = true
				break
			}
			next := src[i+1]
			if isASCIIAlpha(next) {
				j := i + 1
				for j < len(src) && isASCIIAlpha(src[j]) {
					j++
				}
				cmd := src[i+1 : j]
				i = j
				if untrustedTeXCommands[cmd] {
					untrusted = true
				}
				if cmd == "begin" || cmd == "end" {
					for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
						i++
					}
					if i >= len(src) || src[i] != '{' {
						invalid = true
						continue
					}
					i++
					start := i
					for i < len(src) && src[i] != '}' && src[i] != '{' && src[i] != '\\' {
						i++
					}
					if i >= len(src) || src[i] != '}' || i == start {
						invalid = true
						continue
					}
					env := trimBlank(src[start:i])
					i++
					if env == "" {
						invalid = true
						continue
					}
					if cmd == "begin" {
						envStack = append(envStack, env)
					} else {
						if len(envStack) == 0 || envStack[len(envStack)-1] != env {
							invalid = true
						} else {
							envStack = envStack[:len(envStack)-1]
						}
					}
				}
				continue
			}
			// Single control symbol (including \\, \{, \}, \%).
			_, size := utf8.DecodeRuneInString(src[i+1:])
			i += 1 + size
			continue
		}
		if b == '{' {
			braceDepth++
			i++
			continue
		}
		if b == '}' {
			braceDepth--
			if braceDepth < 0 {
				invalid = true
			}
			i++
			continue
		}
		i++
	}
	if braceDepth != 0 || len(envStack) != 0 {
		invalid = true
	}
	if untrusted {
		return CheckMathUntrusted, "This formula uses a disallowed TeX command."
	}
	if invalid {
		return CheckMathInvalid, "This formula has invalid TeX syntax."
	}
	return "", ""
}
