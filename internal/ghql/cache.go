package ghql

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type Cache struct {
	Dir string
	TTL time.Duration
	Now func() time.Time
}

type entry struct {
	Fetched time.Time       `json:"fetched"`
	Body    json.RawMessage `json:"body"`
}

func (c *Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Cache) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(c.Dir, hex.EncodeToString(sum[:])+".json")
}

func (c *Cache) Get(key string) ([]byte, bool) {
	if c == nil || c.Dir == "" {
		return nil, false
	}
	raw, err := os.ReadFile(c.path(key))
	if err != nil {
		return nil, false
	}
	var e entry
	if json.Unmarshal(raw, &e) != nil {
		return nil, false
	}
	if c.now().Sub(e.Fetched) > c.TTL {
		return nil, false
	}
	return e.Body, true
}

func (c *Cache) Put(key string, body []byte) error {
	if c == nil || c.Dir == "" {
		return nil
	}
	if err := os.MkdirAll(c.Dir, 0o750); err != nil {
		return err
	}
	raw, err := json.Marshal(entry{Fetched: c.now().UTC(), Body: body})
	if err != nil {
		return err
	}
	// write then rename so a crash never leaves a torn file
	tmp, err := os.CreateTemp(c.Dir, "put-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), c.path(key)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}
