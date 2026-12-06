package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
)

// The name lists of DNS on this server: the three that are downloaded, by their names in NAME_LISTS, and the
// owner's own names, blocked and allowed, kept in the settings file.
var (
	DownloadedLists = []string{"abroad", "ads", "malware"}
	OwnLists        = []struct{ ID, File string }{{"names_block", "NAMES_BLOCK"}, {"names_allow", "NAMES_ALLOW"}}
)

// The kinds of a name list in dns.lists.
const (
	ListDownloaded = "downloaded"
	ListOwn        = "own"
)

// NameLists are the name lists with their size and their last refresh: for a downloaded list, the time its file of
// facts (names-<list>.info in geoDir, written by names_fetch) was written and the count it holds, or 0 and 0 when
// it was never downloaded; for the owner's own lists, the names in the settings file, and 0 as the time, since
// nothing refreshes them.
func NameLists(geoDir, configPath string) (*v1.NameLists, error) {
	cfg, err := Config(configPath)
	if err != nil {
		return nil, err
	}
	out := &v1.NameLists{Lists: []v1.NameList{}}
	for _, id := range DownloadedLists {
		l := v1.NameList{ID: id, Kind: ListDownloaded}
		path := filepath.Join(geoDir, "names-"+id+".info")
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return nil, err
		default:
			text, err := readSmall(path)
			if err != nil {
				return nil, err
			}
			l.Refreshed = info.ModTime().Unix()
			for _, line := range strings.Split(text, "\n") {
				if f := strings.Fields(line); len(f) == 2 && f[0] == "names" {
					l.Size, _ = strconv.Atoi(f[1])
				}
			}
		}
		out.Lists = append(out.Lists, l)
	}
	for _, own := range OwnLists {
		out.Lists = append(out.Lists, v1.NameList{ID: own.ID, Kind: ListOwn, Size: len(Items(cfg[own.File]))})
	}
	return out, nil
}
