package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Mode int

const (
	ModeRemove Mode = iota
	ModeReplace
)

type Style int

const (
	StyleCLike Style = iota // // and /* */
	StyleHash               // # line comments (python/shell/ruby/toml/yaml...)
)

type Stats struct {
	FilesScanned      int
	FilesChanged      int
	CommentsSanitized int
}

func main() {
	var modeStr string
	var write bool
	var root string

	flag.StringVar(&modeStr, "mode", "remove", "remove|replace")
	flag.BoolVar(&write, "write", false, "apply changes in place (default: dry-run)")
	flag.StringVar(&root, "root", ".", "root directory to scan (default: current directory)")
	flag.Parse()

	var mode Mode
	switch strings.ToLower(modeStr) {
	case "remove":
		mode = ModeRemove
	case "replace":
		mode = ModeReplace
	default:
		die("invalid --mode. use remove|replace")
	}

	
	cLikeExt := map[string]bool{
		".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true, ".hpp": true, ".hh": true,
		".go": true, ".rs": true, ".java": true, ".kt": true, ".kts": true,
		".js": true, ".ts": true, ".jsx": true, ".tsx": true, ".cs": true, ".swift": true, ".zig": true,
	}
	hashExt := map[string]bool{
		".py": true, ".sh": true, ".bash": true, ".zsh": true, ".rb": true, ".pl": true,
		".yml": true, ".yaml": true, ".toml": true, ".ini": true, ".cfg": true,
		".dockerfile": true,
	}

	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "target": true, "build": true, "dist": true,
		"out": true, "vendor": true, ".idea": true, ".vscode": true,
	}

	var stats Stats
	var changedFiles []string

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()

		if d.IsDir() {
			if skipDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}

		
		ext := strings.ToLower(filepath.Ext(name))
		style, ok := pickStyle(name, ext, cLikeExt, hashExt)
		if !ok {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if looksBinary(data) {
			return nil
		}

		stats.FilesScanned++

		var out []byte
		var changed bool
		var sanitized int

		switch style {
		case StyleCLike:
			out, changed, sanitized = processCLike(data, mode)
		case StyleHash:
			out, changed, sanitized = processHashLike(data, mode)
		}

		if changed {
			stats.FilesChanged++
			stats.CommentsSanitized += sanitized
			changedFiles = append(changedFiles, path)

			if write {
				
				if err := os.WriteFile(path, out, 0o644); err != nil {
					return err
				}
			}
		}

		return nil
	})
	if err != nil {
		die(err.Error())
	}

	
	if write {
		fmt.Printf("done. scanned=%d changed_files=%d sanitized_comments=%d\n",
			stats.FilesScanned, stats.FilesChanged, stats.CommentsSanitized)
	} else {
		fmt.Printf("dry-run. scanned=%d would_change_files=%d would_sanitize_comments=%d\n",
			stats.FilesScanned, stats.FilesChanged, stats.CommentsSanitized)
		if len(changedFiles) > 0 {
			fmt.Println("files:")
			for _, f := range changedFiles {
				fmt.Println(" -", f)
			}
		}
	}
}

func die(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

func pickStyle(filename, ext string, cLike, hash map[string]bool) (Style, bool) {
	low := strings.ToLower(filename)
	if low == "dockerfile" {
		return StyleHash, true
	}
	if cLike[ext] {
		return StyleCLike, true
	}
	if hash[ext] {
		return StyleHash, true
	}
	return 0, false
}

func looksBinary(b []byte) bool {
	
	return bytes.IndexByte(b, 0) != -1
}

func hasNonASCII(s []byte) bool {
	for _, c := range s {
		if c >= 0x80 {
			return true
		}
	}
	return false
}

func sanitizeToEnglishPlaceholder(content []byte) []byte {
	
	
	var buf []byte
	removed := false

	for _, c := range content {
		if c < 0x80 {
			
			buf = append(buf, c)
		} else {
			removed = true
		}
	}

	trimmed := bytes.TrimSpace(buf)
	if len(trimmed) == 0 {
		return []byte("[non-English comment removed]")
	}
	if removed {
		
		
		out := append(bytes.TrimRight(buf, " \t"), []byte(" [non-English removed]")...)
		return bytes.TrimSpace(out)
	}
	return bytes.TrimSpace(buf)
}

// -------------------- C-like scanner --------------------
// supports: // line comment, /* block comment */
// protects: "string", 'char', `raw string` (backticks)
func processCLike(src []byte, mode Mode) ([]byte, bool, int) {
	const (
		stNormal = iota
		stLineComment
		stBlockComment
		stStringD
		stStringS
		stRaw
	)

	var out []byte
	changed := false
	sanitizedCount := 0

	state := stNormal
	i := 0
	n := len(src)

	// helpers for comment regions
	var commentStart int
	var linePrefix []byte // "//" or "///" or "//!<" etc

	flushRange := func(a, b int) {
		if b > a {
			out = append(out, src[a:b]...)
		}
	}

	for i < n {
		switch state {
		case stNormal:
			// enter strings
			if src[i] == '"' {
				out = append(out, src[i])
				i++
				state = stStringD
				continue
			}
			if src[i] == '\'' {
				out = append(out, src[i])
				i++
				state = stStringS
				continue
			}
			if src[i] == '`' {
				out = append(out, src[i])
				i++
				state = stRaw
				continue
			}

			// line comment //
			if i+1 < n && src[i] == '/' && src[i+1] == '/' {
				// copy bytes before comment start is already in out (we append sequentially),
				// so we start capturing comment.
				// build prefix: //, ///, //! and optional < after it
				prefix := []byte{'/', '/'}
				j := i + 2
				if j < n && (src[j] == '/' || src[j] == '!') {
					prefix = append(prefix, src[j])
					j++
					if j < n && src[j] == '<' {
						prefix = append(prefix, src[j])
						j++
					}
				}
				linePrefix = prefix
				commentStart = j
				out = append(out, prefix...)
				i = j
				state = stLineComment
				continue
			}

			// block comment /*
			if i+1 < n && src[i] == '/' && src[i+1] == '*' {
				// write the opener
				out = append(out, '/', '*')
				i += 2
				commentStart = i
				state = stBlockComment
				continue
			}

			out = append(out, src[i])
			i++

		case stStringD:
			// escape
			if src[i] == '\\' && i+1 < n {
				out = append(out, src[i], src[i+1])
				i += 2
				continue
			}
			out = append(out, src[i])
			if src[i] == '"' {
				state = stNormal
			}
			i++

		case stStringS:
			if src[i] == '\\' && i+1 < n {
				out = append(out, src[i], src[i+1])
				i += 2
				continue
			}
			out = append(out, src[i])
			if src[i] == '\'' {
				state = stNormal
			}
			i++

		case stRaw:
			out = append(out, src[i])
			if src[i] == '`' {
				state = stNormal
			}
			i++

		case stLineComment:
			// until newline
			if i >= n || src[i] == '\n' {
				// comment content is src[commentStart:i]
				content := src[commentStart:i]
				if hasNonASCII(content) {
					changed = true
					sanitizedCount++

					switch mode {
					case ModeRemove:
						// remove content entirely: keep nothing (prefix already appended)
						// but also remove prefix we appended by rolling back to before prefix
						// -> easier: rebuild by removing last len(linePrefix) bytes and not writing them
						out = out[:len(out)-len(linePrefix)]
					case ModeReplace:
						eng := sanitizeToEnglishPlaceholder(content)
						if len(eng) > 0 {
							out = append(out, ' ')
							out = append(out, eng...)
						}
					}
				} else {
					// keep original comment content
					flushRange(commentStart, i)
				}

				// emit newline
				if i < n && src[i] == '\n' {
					out = append(out, '\n')
					i++
				}
				state = stNormal
				continue
			}
			i++

		case stBlockComment:
			// find closing */
			if i+1 < n && src[i] == '*' && src[i+1] == '/' {
				content := src[commentStart:i]
				if hasNonASCII(content) {
					changed = true
					sanitizedCount++

					switch mode {
					case ModeRemove:
						// remove whole block comment including opener we already wrote (/*)
						out = out[:len(out)-2]
						// skip closing */
					case ModeReplace:
						eng := sanitizeToEnglishPlaceholder(content)
						out = append(out, ' ')
						out = append(out, eng...)
						out = append(out, ' ')
					}
				} else {
					flushRange(commentStart, i)
				}

				// append closing */
				if !(mode == ModeRemove && hasNonASCII(src[commentStart:i])) {
					out = append(out, '*', '/')
				}
				i += 2
				state = stNormal
				continue
			}
			i++
		}
	}

	// if file ends in comment without newline
	if state == stLineComment {
		content := src[commentStart:n]
		if hasNonASCII(content) {
			changed = true
			sanitizedCount++
			switch mode {
			case ModeRemove:
				out = out[:len(out)-len(linePrefix)]
			case ModeReplace:
				eng := sanitizeToEnglishPlaceholder(content)
				if len(eng) > 0 {
					out = append(out, ' ')
					out = append(out, eng...)
				}
			}
		} else {
			out = append(out, content...)
		}
	}

	return out, changed, sanitizedCount
}

// -------------------- Hash-like scanner --------------------
// supports: # line comment

func processHashLike(src []byte, mode Mode) ([]byte, bool, int) {
	const (
		stNormal = iota
		stLineComment
		stStringD
		stStringS
		stTripleD
		stTripleS
	)

	var out []byte
	changed := false
	sanitizedCount := 0

	state := stNormal
	i := 0
	n := len(src)

	var commentStart int
	var commentMarkPos int // where '#' started in output to rollback on remove

	for i < n {
		switch state {
		case stNormal:
			// triple quotes
			if i+2 < n && src[i] == '"' && src[i+1] == '"' && src[i+2] == '"' {
				out = append(out, '"', '"', '"')
				i += 3
				state = stTripleD
				continue
			}
			if i+2 < n && src[i] == '\'' && src[i+1] == '\'' && src[i+2] == '\'' {
				out = append(out, '\'', '\'', '\'')
				i += 3
				state = stTripleS
				continue
			}

			// normal quotes
			if src[i] == '"' {
				out = append(out, src[i])
				i++
				state = stStringD
				continue
			}
			if src[i] == '\'' {
				out = append(out, src[i])
				i++
				state = stStringS
				continue
			}

			// line comment #
			if src[i] == '#' {
				commentMarkPos = len(out)
				out = append(out, '#')
				i++
				commentStart = i
				state = stLineComment
				continue
			}

			out = append(out, src[i])
			i++

		case stStringD:
			if src[i] == '\\' && i+1 < n {
				out = append(out, src[i], src[i+1])
				i += 2
				continue
			}
			out = append(out, src[i])
			if src[i] == '"' {
				state = stNormal
			}
			i++

		case stStringS:
			if src[i] == '\\' && i+1 < n {
				out = append(out, src[i], src[i+1])
				i += 2
				continue
			}
			out = append(out, src[i])
			if src[i] == '\'' {
				state = stNormal
			}
			i++

		case stTripleD:
			out = append(out, src[i])
			if i+2 < n && src[i] == '"' && src[i+1] == '"' && src[i+2] == '"' {
				out = append(out, src[i+1], src[i+2])
				i += 3
				state = stNormal
				continue
			}
			i++

		case stTripleS:
			out = append(out, src[i])
			if i+2 < n && src[i] == '\'' && src[i+1] == '\'' && src[i+2] == '\'' {
				out = append(out, src[i+1], src[i+2])
				i += 3
				state = stNormal
				continue
			}
			i++

		case stLineComment:
			if i >= n || src[i] == '\n' {
				content := src[commentStart:i]
				if hasNonASCII(content) {
					changed = true
					sanitizedCount++
					switch mode {
					case ModeRemove:
						// remove entire comment including '#'
						out = out[:commentMarkPos]
					case ModeReplace:
						eng := sanitizeToEnglishPlaceholder(content)
						out = append(out, ' ')
						out = append(out, eng...)
					}
				} else {
					out = append(out, content...)
				}

				if i < n && src[i] == '\n' {
					out = append(out, '\n')
					i++
				}
				state = stNormal
				continue
			}
			i++
		}
	}

	// end file in comment
	if state == stLineComment {
		content := src[commentStart:n]
		if hasNonASCII(content) {
			changed = true
			sanitizedCount++
			switch mode {
			case ModeRemove:
				out = out[:commentMarkPos]
			case ModeReplace:
				eng := sanitizeToEnglishPlaceholder(content)
				out = append(out, ' ')
				out = append(out, eng...)
			}
		} else {
			out = append(out, content...)
		}
	}

	return out, changed, sanitizedCount
}
