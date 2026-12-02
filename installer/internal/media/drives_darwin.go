//go:build darwin

package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// ListDrives fragt diskutil nach den Platten. diskutil liefert plist, plutil
// macht daraus JSON fuer ParseDiskutil.
func ListDrives(ctx context.Context) ([]Drive, error) {
	physical, err := diskutilJSON(ctx, "list", "-plist", "physical")
	if err != nil {
		return nil, err
	}
	all, err := diskutilJSON(ctx, "list", "-plist")
	if err != nil {
		return nil, err
	}
	root, err := diskutilJSON(ctx, "info", "-plist", "/")
	if err != nil {
		return nil, err
	}
	list, err := mergeContainers(physical, all)
	if err != nil {
		return nil, err
	}
	var doc dutilList
	if err := json.Unmarshal(physical, &doc); err != nil {
		return nil, fmt.Errorf("media: diskutil physical list: %w", err)
	}
	infos := make(map[string][]byte, len(doc.WholeDisks))
	for _, id := range doc.WholeDisks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Eine fehlgeschlagene Info laesst diese Platte weg.
		info, err := diskutilJSON(ctx, "info", "-plist", id)
		if err != nil {
			continue
		}
		infos[id] = info
	}
	return ParseDiskutil(list, infos, root)
}

// diskutilJSON fuehrt diskutil mit den Argumenten aus und wandelt die plist-Ausgabe
// per plutil in JSON um.
func diskutilJSON(ctx context.Context, args ...string) ([]byte, error) {
	plist, err := exec.CommandContext(ctx, "diskutil", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("media: diskutil %s: %w", strings.Join(args, " "), err)
	}
	cmd := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", "-")
	cmd.Stdin = bytes.NewReader(plist)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("media: plutil: %w", err)
	}
	return out, nil
}
