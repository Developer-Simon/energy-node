package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// dutilList ist der Teil von "diskutil list -plist" als JSON, den die Auswertung braucht.
type dutilList struct {
	WholeDisks            []string    `json:"WholeDisks"`
	AllDisksAndPartitions []dutilDisk `json:"AllDisksAndPartitions"`
}

type dutilDisk struct {
	DeviceIdentifier   string        `json:"DeviceIdentifier"`
	Size               int64         `json:"Size"`
	Content            string        `json:"Content"`
	APFSPhysicalStores []dutilStore  `json:"APFSPhysicalStores"`
	APFSVolumes        []dutilVolume `json:"APFSVolumes"`
	Partitions         []dutilVolume `json:"Partitions"`
}

type dutilStore struct {
	DeviceIdentifier string `json:"DeviceIdentifier"`
}

type dutilVolume struct {
	DeviceIdentifier string `json:"DeviceIdentifier"`
	VolumeName       string `json:"VolumeName"`
	Content          string `json:"Content"`
	Size             int64  `json:"Size"`
}

// dutilInfo ist der Teil von "diskutil info -plist" als JSON.
type dutilInfo struct {
	ParentWholeDisk        string           `json:"ParentWholeDisk"`
	APFSContainerReference string           `json:"APFSContainerReference"`
	APFSPhysicalStores     []dutilInfoStore `json:"APFSPhysicalStores"`
	Internal               *bool            `json:"Internal"`
	RemovableMedia         bool             `json:"RemovableMedia"`
	Removable              bool             `json:"Removable"`
	BusProtocol            string           `json:"BusProtocol"`
	MediaName              string           `json:"MediaName"`
	IORegistryEntryName    string           `json:"IORegistryEntryName"`
	Size                   int64            `json:"Size"`
	TotalSize              int64            `json:"TotalSize"`
}

type dutilInfoStore struct {
	APFSPhysicalStore string `json:"APFSPhysicalStore"`
}

var diskutilWholeRE = regexp.MustCompile(`^(disk\d+)`)

// diskutilWholeDisk liefert die ganze Platte zu einer Kennung wie disk0s2 (-> disk0).
func diskutilWholeDisk(id string) (string, error) {
	m := diskutilWholeRE.FindStringSubmatch(id)
	if m == nil {
		return "", fmt.Errorf("media: diskutil: unbekannte Kennung %q", id)
	}
	return m[1], nil
}

// mergeContainers haengt die APFS-Container aus "diskutil list -plist" an die
// Liste der physischen Platten. Die Liste "physical" kennt keine Container.
func mergeContainers(physical, all []byte) ([]byte, error) {
	var p, a dutilList
	if err := json.Unmarshal(physical, &p); err != nil {
		return nil, fmt.Errorf("media: diskutil physical list: %w", err)
	}
	if err := json.Unmarshal(all, &a); err != nil {
		return nil, fmt.Errorf("media: diskutil list: %w", err)
	}
	seen := make(map[string]bool, len(p.AllDisksAndPartitions))
	for _, d := range p.AllDisksAndPartitions {
		seen[d.DeviceIdentifier] = true
	}
	for _, d := range a.AllDisksAndPartitions {
		if len(d.APFSPhysicalStores) == 0 || seen[d.DeviceIdentifier] {
			continue
		}
		seen[d.DeviceIdentifier] = true
		p.AllDisksAndPartitions = append(p.AllDisksAndPartitions, d)
	}
	return json.Marshal(p)
}

// ParseDiskutil liefert die Laufwerke ohne das Systemlaufwerk. list ist
// "diskutil list -plist physical" mit den Containern aus mergeContainers,
// infos enthaelt "diskutil info -plist" je Platte, root die Ausgabe fuer "/".
// Fail closed: ohne ParentWholeDisk oder ohne gefundenen physischen Speicher
// des Containers ist das ein Fehler. Platten ohne lesbare Info fallen weg.
func ParseDiskutil(list []byte, infos map[string][]byte, root []byte) ([]Drive, error) {
	var l dutilList
	if err := json.Unmarshal(list, &l); err != nil {
		return nil, fmt.Errorf("media: diskutil list: %w", err)
	}
	var r dutilInfo
	if err := json.Unmarshal(root, &r); err != nil {
		return nil, fmt.Errorf("media: diskutil root info: %w", err)
	}
	if r.ParentWholeDisk == "" {
		return nil, errors.New("media: diskutil root info: ParentWholeDisk fehlt")
	}
	entries := make(map[string]dutilDisk, len(l.AllDisksAndPartitions))
	for _, d := range l.AllDisksAndPartitions {
		entries[d.DeviceIdentifier] = d
	}

	hidden, err := diskutilSystemDisks(r, entries)
	if err != nil {
		return nil, err
	}

	volumes, err := diskutilContainerVolumes(l.AllDisksAndPartitions)
	if err != nil {
		return nil, err
	}

	drives := make([]Drive, 0, len(l.WholeDisks))
	for _, id := range l.WholeDisks {
		if hidden[id] {
			continue
		}
		entry, inList := entries[id]
		if inList && len(entry.APFSPhysicalStores) > 0 {
			continue
		}
		raw, ok := infos[id]
		if !ok {
			continue
		}
		var info dutilInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			continue
		}
		size := info.TotalSize
		if size == 0 {
			size = info.Size
		}
		if size <= 0 {
			continue
		}
		parts := make([]Partition, 0, len(entry.Partitions)+len(volumes[id]))
		for _, p := range entry.Partitions {
			parts = append(parts, Partition{Name: p.DeviceIdentifier, Label: p.VolumeName, FSType: p.Content})
		}
		parts = append(parts, volumes[id]...)
		drives = append(drives, info.drive(id, size, parts))
	}
	return drives, nil
}

// diskutilSystemDisks sammelt die Platten des Systems: die Eltern-Platte von /,
// die ganzen Platten der Speicher des Containers von / und der Container selbst.
// Speicher auf synthetischen Containern werden rekursiv aufgeloest.
func diskutilSystemDisks(root dutilInfo, entries map[string]dutilDisk) (map[string]bool, error) {
	hidden := make(map[string]bool)
	queue := []string{root.ParentWholeDisk}
	if root.APFSContainerReference != "" {
		queue = append(queue, root.APFSContainerReference)
	}
	for _, s := range root.APFSPhysicalStores {
		queue = append(queue, s.APFSPhysicalStore)
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		whole, err := diskutilWholeDisk(id)
		if err != nil {
			return nil, err
		}
		if hidden[whole] {
			continue
		}
		hidden[whole] = true
		if e, ok := entries[whole]; ok {
			for _, s := range e.APFSPhysicalStores {
				queue = append(queue, s.DeviceIdentifier)
			}
		}
	}
	if root.APFSContainerReference != "" && len(root.APFSPhysicalStores) == 0 {
		if e, ok := entries[root.APFSContainerReference]; !ok || len(e.APFSPhysicalStores) == 0 {
			return nil, errors.New("media: diskutil: kein physischer Speicher fuer den Systemcontainer gefunden")
		}
	}
	return hidden, nil
}

// diskutilContainerVolumes liefert die APFS-Volumes je Platte, auf der ein
// Speicher des Containers liegt.
func diskutilContainerVolumes(disks []dutilDisk) (map[string][]Partition, error) {
	out := make(map[string][]Partition)
	for _, c := range disks {
		if len(c.APFSPhysicalStores) == 0 {
			continue
		}
		seen := make(map[string]bool)
		for _, s := range c.APFSPhysicalStores {
			whole, err := diskutilWholeDisk(s.DeviceIdentifier)
			if err != nil {
				return nil, err
			}
			if seen[whole] {
				continue
			}
			seen[whole] = true
			for _, v := range c.APFSVolumes {
				out[whole] = append(out[whole], Partition{Name: v.DeviceIdentifier, Label: v.VolumeName, FSType: "apfs"})
			}
		}
	}
	return out, nil
}

func (i dutilInfo) drive(id string, size int64, parts []Partition) Drive {
	model := strings.TrimSpace(i.MediaName)
	if model == "" {
		model = strings.TrimSpace(i.IORegistryEntryName)
	}
	if model == "" {
		model = id
	}
	return Drive{
		Path:       "/dev/" + id,
		Model:      model,
		Size:       size,
		Transport:  diskutilTransport(i.BusProtocol),
		Removable:  diskutilRemovable(i),
		Partitions: parts,
	}
}

func diskutilTransport(bus string) string {
	switch bus {
	case "USB":
		return "usb"
	case "Secure Digital":
		return "mmc"
	case "SATA":
		return "sata"
	case "PCI-Express", "Apple Fabric":
		return "nvme"
	case "Disk Image":
		return "image"
	}
	return strings.ToLower(bus)
}

// diskutilRemovable: Disk-Images gelten als intern, auch wenn sie Wechselmedium melden.
func diskutilRemovable(i dutilInfo) bool {
	if i.BusProtocol == "Disk Image" {
		return false
	}
	return i.RemovableMedia || i.Removable || (i.Internal != nil && !*i.Internal)
}
