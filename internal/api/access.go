package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/MohZeh/Darban-OVPN/internal/identity"
	"github.com/MohZeh/Darban-OVPN/internal/ledger"
	"github.com/MohZeh/Darban-OVPN/internal/strictjson"
)

// AccessFile is the name, in Dir, of the channels' access: whether each channel is open, and its ceiling, the scopes
// it may use. Only root writes it, from the SSH menu (darban-core api access); no verb of the interface does, so the
// interface can never change its own access. Root's channel has no ceiling.
const AccessFile = "access.json"

const (
	accessVersion = 1
	maxAccessFile = 64 << 10
)

// Scopes are the five scopes of the machine interface.
var Scopes = []identity.Scope{identity.ScopeRead, identity.ScopeManage, identity.ScopeSettings, identity.ScopeNetwork,
	identity.ScopeAdmin}

// ChannelAccess is one channel's: open or not, and its ceiling.
type ChannelAccess struct {
	Open   bool             `json:"open"`
	Scopes []identity.Scope `json:"scopes"`
}

// Access is the file.
type Access struct {
	Version  int           `json:"version"`
	Panel    ChannelAccess `json:"panel"`
	Telegram ChannelAccess `json:"telegram"`
}

// DefaultAccess is the access of a server whose file is not written yet: the panel open with every scope (only a
// process of the group darban-api reaches its socket); the bot closed, with read, manage and settings for when it is
// opened. network and admin are opened for the bot only from the SSH menu.
func DefaultAccess() Access {
	return Access{Version: accessVersion,
		Panel:    ChannelAccess{Open: true, Scopes: slices.Clone(Scopes)},
		Telegram: ChannelAccess{Open: false, Scopes: []identity.Scope{identity.ScopeRead, identity.ScopeManage, identity.ScopeSettings}}}
}

// Validate is called by strictjson on the file it decoded.
func (a *Access) Validate() error {
	if a.Version != accessVersion {
		return fmt.Errorf("the access has version %d, which this version does not know", a.Version)
	}
	for _, c := range []ChannelAccess{a.Panel, a.Telegram} {
		if c.Scopes == nil {
			return errors.New("a channel has no list of scopes")
		}
		seen := map[identity.Scope]bool{}
		for _, sc := range c.Scopes {
			if !slices.Contains(Scopes, sc) || seen[sc] {
				return fmt.Errorf("%q is not a scope, or is there twice", sc)
			}
			seen[sc] = true
		}
	}
	return nil
}

func (s *Service) accessPath() string { return filepath.Join(s.Dir, AccessFile) }

// ReadAccess is the access as the file holds it, or DefaultAccess when there is none. A file that is there but
// cannot be read closes every channel but root's (H6).
func (s *Service) ReadAccess() (Access, error) {
	data, exists, err := ledger.ReadFile(s.accessPath(), maxAccessFile)
	if err != nil {
		return Access{}, err
	}
	if !exists {
		return DefaultAccess(), nil
	}
	var a Access
	if err := strictjson.Decode(data, &a); err != nil {
		return Access{}, ledger.Damaged(s.accessPath(), "%v", err)
	}
	return a, nil
}

// WriteAccess sets one channel's access: root's, from the SSH menu.
func (s *Service) WriteAccess(ch identity.Channel, c ChannelAccess) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	unlock, err := lock(s.accessPath() + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	a, err := s.ReadAccess()
	if err != nil {
		return err
	}
	switch ch {
	case identity.Panel:
		a.Panel = c
	case identity.Telegram:
		a.Telegram = c
	default:
		return fmt.Errorf("%w: only the panel's and the bot's access are set", identity.ErrInvalid)
	}
	if err := a.Validate(); err != nil {
		return fmt.Errorf("%w: %v", identity.ErrInvalid, err)
	}
	data, err := json.MarshalIndent(a, "", " ")
	if err != nil {
		return err
	}
	return ledger.Write(s.accessPath(), append(data, '\n'))
}

// open refuses a verb of scope on ch when the channel is closed or the scope is above its ceiling.
func (s *Service) open(ch identity.Channel, scope identity.Scope) error {
	if ch == identity.Root {
		return nil
	}
	a, err := s.ReadAccess()
	if err != nil {
		return err
	}
	c := a.Panel
	if ch == identity.Telegram {
		c = a.Telegram
	}
	if !c.Open {
		return fmt.Errorf("%w: the %s channel is closed", ErrChannelClosed, ch)
	}
	if !slices.Contains(c.Scopes, scope) {
		return fmt.Errorf("%w: the scope %s is not open for the %s channel", ErrChannelClosed, scope, ch)
	}
	return nil
}
