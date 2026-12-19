package desk

import (
	"errors"
	"path/filepath"
)

// Input is the entire set of client-controlled parameters. In particular the
// desktop client cannot ask the backend to open an arbitrary path or URL.
type Input struct {
	Symbol   string   `json:"symbol"`
	Flag     bool     `json:"flag"`
	Key      string   `json:"key"`
	Settings Settings `json:"settings"`
	Index    int      `json:"index"`
	Digest   string   `json:"digest"`
}

type Bridge struct {
	service func() *Service
	launch  func(string) error
}

// NewBridge separates shell integration from state and storage.
func NewBridge(service *Service, launch func(string) error) *Bridge {
	return NewLazyBridge(func() *Service { return service }, launch)
}

// NewLazyBridge allows Windows to acquire the single-instance lock before
// the first IPC request can open the user's profile or start polling.
func NewLazyBridge(service func() *Service, launch func(string) error) *Bridge {
	return &Bridge{service: service, launch: launch}
}

// Call is the sole IPC binding. Development previews use the identical
// dispatcher with synthetic providers and a disabled shell launcher.
func (b *Bridge) Call(action string, in Input) (any, error) {
	s := b.service()
	switch action {
	case "snapshot":
		return s.Snapshot(in.Symbol), nil
	case "demo":
		return s.Example(in.Symbol), nil
	case "subscribe":
		return s.Subscribe(in.Symbol)
	case "pause":
		return nil, s.Pause(in.Symbol, in.Flag)
	case "fusion":
		return nil, s.SetFusion(in.Symbol, in.Flag)
	case "remove":
		err := s.Remove(in.Symbol, in.Flag)
		// The subscription is already gone on a partial disk failure.
		// Dismiss the destructive confirmation even when cleanup warns.
		if errors.Is(err, errPartialPurge) {
			return err.Error(), nil
		}
		return nil, err
	case "refresh":
		return nil, s.Refresh(in.Symbol)
	case "save":
		return nil, s.Save(in.Settings, in.Key, in.Flag)
	case "preview":
		return s.Preview(in.Symbol)
	case "analyze":
		return nil, s.Analyze(in.Symbol, in.Digest)
	case "cancel":
		s.CancelAnalysis(in.Symbol)
		return nil, nil
	case "source":
		link, err := s.SourceURL(in.Symbol, in.Index)
		if err != nil {
			return nil, err
		}
		return nil, b.launch(link)
	case "folder":
		path, err := s.Folder(in.Symbol)
		if err != nil {
			return nil, err
		}
		if in.Symbol != "" {
			path = filepath.Dir(path)
		}
		return nil, b.launch(path)
	default:
		return nil, errors.New("未知操作")
	}
}
