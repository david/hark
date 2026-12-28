package events

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/david/hark/hark-server/internal/core"
)

type FilePath struct {
	value string
}

func ParseFilePath(raw string) (FilePath, error) {
	if strings.ContainsRune(raw, 0) || !filepath.IsAbs(raw) || filepath.Clean(raw) != raw {
		return FilePath{}, fmt.Errorf("file %q is not a clean absolute path", raw)
	}
	return FilePath{raw}, nil
}

func (f FilePath) String() string {
	return f.value
}

func (f FilePath) Dir() string {
	return filepath.Dir(f.value)
}

func (f FilePath) MarshalText() ([]byte, error) {
	return []byte(f.value), nil
}

func (f *FilePath) UnmarshalText(raw []byte) (err error) {
	*f, err = ParseFilePath(string(raw))
	return err
}

// "unknown" is for a past session's file, whose text was never recorded.
type FileHash struct {
	value string
}

const unknownHash = "unknown"

func HashOf(data []byte) FileHash {
	sum := sha256.Sum256(data)
	return FileHash{hex.EncodeToString(sum[:])}
}

func UnknownHash() FileHash {
	return FileHash{unknownHash}
}

func ParseFileHash(raw string) (FileHash, error) {
	if raw == unknownHash {
		return UnknownHash(), nil
	}
	if len(raw) != 64 || strings.ToLower(raw) != raw {
		return FileHash{}, fmt.Errorf("sha256 %q is not 64 lowercase hex digits or \"unknown\"", raw)
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return FileHash{}, fmt.Errorf("sha256 %q is not 64 lowercase hex digits or \"unknown\"", raw)
	}
	return FileHash{raw}, nil
}

func (h FileHash) Known() bool {
	return h.value != unknownHash
}

func (h FileHash) String() string {
	return h.value
}

func (h FileHash) MarshalText() ([]byte, error) {
	return []byte(h.value), nil
}

func (h *FileHash) UnmarshalText(raw []byte) (err error) {
	*h, err = ParseFileHash(string(raw))
	return err
}

type LoadedFile struct {
	Path   FilePath `json:"path"`
	SHA256 FileHash `json:"sha256"`
}

type LoadedFiles struct {
	set     bool
	unknown bool
	files   []LoadedFile
}

func NewLoadedFiles(files []LoadedFile) (LoadedFiles, error) {
	var paths []string
	for _, file := range files {
		if file.Path.value == "" || file.SHA256.value == "" {
			return LoadedFiles{}, errors.New("a loaded file needs a path and a sha256")
		}
		if slices.Contains(paths, file.Path.value) {
			return LoadedFiles{}, fmt.Errorf("file %s is loaded twice", file.Path)
		}
		paths = append(paths, file.Path.value)
	}
	return LoadedFiles{set: true, files: slices.Clone(files)}, nil
}

func UnknownFiles() LoadedFiles {
	return LoadedFiles{set: true, unknown: true}
}

// Files reports false when the files are unknown.
func (f LoadedFiles) Files() ([]LoadedFile, bool) {
	return slices.Clone(f.files), !f.unknown
}

func (f LoadedFiles) MarshalJSONTo(enc *jsontext.Encoder) error {
	switch {
	case !f.set:
		return errors.New("the loaded files are not set")
	case f.unknown:
		return enc.WriteToken(jsontext.String("unknown"))
	}
	return json.MarshalEncode(enc, append([]LoadedFile{}, f.files...))
}

func (f *LoadedFiles) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	switch dec.PeekKind() {
	case '"':
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "unknown" {
			return fmt.Errorf(`files must be a list or "unknown", not %q`, token.String())
		}
		*f = UnknownFiles()
		return nil
	case '[':
		var files []LoadedFile
		if err := json.UnmarshalDecode(dec, &files, json.RejectUnknownMembers(true)); err != nil {
			return err
		}
		loaded, err := NewLoadedFiles(files)
		*f = loaded
		return err
	}
	return errors.New(`files must be a list or "unknown"`)
}

type ContextLoaded struct {
	SessionID SessionID    `json:"sessionId"`
	Files     LoadedFiles  `json:"files"`
	Skills    SkillCatalog `json:"skills"`
}

func (ContextLoaded) Type() string {
	return "context-loaded.v1"
}

func (e ContextLoaded) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag()}
}
