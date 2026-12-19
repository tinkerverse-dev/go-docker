package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Record captures container lifecycle metadata persisted by Store.
type Record struct {
	Name       string    `json:"name"`
	Hostname   string    `json:"hostname"`
	Command    []string  `json:"command"`
	Status     string    `json:"status"`
	ExitCode   int       `json:"exit_code"`
	PID        int       `json:"pid"`
	Rootfs     string    `json:"rootfs,omitempty"`
	Mounts     []string  `json:"mounts,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// Store persists per-container metadata and captured log streams under Dir.
type Store struct {
	Dir string
}

// New creates a container state store rooted at dir.
func New(dir string) *Store {
	return &Store{Dir: dir}
}

// ValidateName verifies that a container identifier is safe for directory paths.
func ValidateName(name string) error {
	if name == "" {
		return errors.New("container name cannot be empty")
	}
	if strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") || name == "." {
		return fmt.Errorf("invalid container name %q", name)
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return fmt.Errorf("invalid character %q in container name %q", r, name)
	}
	return nil
}

func (s *Store) containerDir(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, name), nil
}

// Save writes rec atomically to <Dir>/<name>/meta.json.
func (s *Store) Save(rec Record) error {
	cdir, err := s.containerDir(rec.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cdir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	metaPath := filepath.Join(cdir, "meta.json")
	tmpPath := fmt.Sprintf("%s.%d.tmp", metaPath, time.Now().UnixNano())
	if err := os.WriteFile(tmpPath, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, metaPath)
}

// Load reads container metadata for name.
func (s *Store) Load(name string) (Record, error) {
	cdir, err := s.containerDir(name)
	if err != nil {
		return Record{}, err
	}
	raw, err := os.ReadFile(filepath.Join(cdir, "meta.json"))
	if err != nil {
		return Record{}, err
	}
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// List returns all valid container records sorted by newest creation time first.
func (s *Store) List() ([]Record, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var records []Record
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		rec, err := s.Load(e.Name())
		if err != nil {
			continue
		}
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].Name < records[j].Name
		}
		return records[i].CreatedAt.After(records[j].CreatedAt)
	})
	return records, nil
}

// LogPath ensures the container directory exists and returns its log file path.
func (s *Store) LogPath(name string) (string, error) {
	cdir, err := s.containerDir(name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(cdir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(cdir, "container.log"), nil
}

// ReadLogs returns the captured stdout/stderr log for name.
func (s *Store) ReadLogs(name string) (string, error) {
	cdir, err := s.containerDir(name)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(cdir, "container.log"))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Remove deletes metadata and logs for name.
func (s *Store) Remove(name string) error {
	cdir, err := s.containerDir(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(cdir); err != nil {
		return err
	}
	return os.RemoveAll(cdir)
}
