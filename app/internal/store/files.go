// Package store owns the on-disk boundary. The UI can request only known
// operations on validated symbols, never arbitrary paths.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Syoong-s/stock/app/internal/market"
)

const (
	Settings = "settings.json"
	Calendar = "calendar.json"
	Week     = "week.json"
	Quotes   = "quotes.jsonl"
	History  = "history.json"
	Log      = "predictions.json"
	Report   = "research.json"
)

type Files struct{ Root string }

// Path accepts a closed set of file names to prevent path traversal.
func (f Files) Path(symbol, file string) (string, error) {
	if (file == Settings || file == Calendar) && symbol == "" {
		return filepath.Join(f.Root, file), nil
	}
	if market.ValidSymbol(symbol) {
		switch file {
		case Week, Quotes, History, Log, Report:
			return filepath.Join(f.Root, "stocks", symbol, file), nil
		}
	}
	return "", errors.New("无效的股票或文件名")
}

// Bytes bounds reads even when a file was modified by another program.
func (f Files) Bytes(symbol, file string) ([]byte, error) {
	path, err := f.Path(symbol, file)
	if err != nil {
		return nil, err
	}
	reader, err := openSnapshot(path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	const limit = 8 << 20
	readLimit := int64(limit)
	if file == Quotes {
		readLimit = quoteLimit
	}
	b, err := io.ReadAll(io.LimitReader(reader, readLimit+1))
	if int64(len(b)) > readLimit {
		return nil, errors.New("本地文件过大，读取已停止")
	}
	return b, err
}

// Read returns an absent file separately from an invalid file.
func (f Files) Read(symbol, file string, v any) error {
	b, err := f.Bytes(symbol, file)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, v) != nil {
		return fmt.Errorf("%s 不是有效的 JSON 文件", file)
	}
	return nil
}

// Write commits via a same-directory, synced temporary file. If writing or
// replacement fails, the previous complete snapshot remains in place.
func (f Files) Write(symbol, file string, v any) error {
	path, err := f.Path(symbol, file)
	if err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeSnapshot(path, data)
}

// writeSnapshot is shared by JSON snapshots and compacted quote journals.
func writeSnapshot(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".guanwei-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return replaceSnapshot(tmp.Name(), path)
}

// Purge removes only data files owned by this application. Other files a user
// may have placed under the same directory are never recursively deleted.
func (f Files) Purge(symbol string) error {
	for _, name := range []string{Week, Quotes, History, Report, Log} {
		path, err := f.Path(symbol, name)
		if err != nil {
			return err
		}
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Vault protects API keys with a platform primitive, binding the ciphertext
// to the selected provider URL. Browser previews inject a non-network stub.
type Vault interface {
	Seal(secret, endpoint string) (string, error)
	Open(ciphertext, endpoint string) (string, error)
}
