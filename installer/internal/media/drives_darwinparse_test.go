package media

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Die Listeneintraege fuer USB-Stick und externe APFS-Platte sind von Hand nach
// dem Muster der aufgezeichneten Ausgaben gebaut, weil es dafuer keinen Mitschnitt gibt.
// Die Infos dazu (info-usb.json, info-external-apfs.json) sind ebenfalls handgebaut.
const darwinDisk0Entry = `{"DeviceIdentifier":"disk0","Size":348966092800,"Content":"GUID_partition_scheme","Partitions":[{"DeviceIdentifier":"disk0s1","Content":"Apple_APFS_ISC","Size":524288000},{"DeviceIdentifier":"disk0s2","Content":"Apple_APFS","Size":343073095680},{"DeviceIdentifier":"disk0s3","Content":"Apple_APFS_Recovery","Size":5368668672}]}`

const darwinUsbEntry = `{"DeviceIdentifier":"disk4","Size":32010928128,"Content":"FDisk_partition_scheme","Partitions":[{"DeviceIdentifier":"disk4s1","Content":"Windows_FAT_32","VolumeName":"STICK","Size":32000000000}]}`

const darwinRamDiskEntry = `{"DeviceIdentifier":"disk7","Size":134217728,"Content":"","Partitions":[]}`

const darwinExternalDiskEntry = `{"DeviceIdentifier":"disk5","Size":1000204886016,"Content":"GUID_partition_scheme","Partitions":[{"DeviceIdentifier":"disk5s2","Content":"Apple_APFS","Size":999000000000}]}`

const darwinExternalContainerEntry = `{"DeviceIdentifier":"disk6","Size":999000000000,"Content":"Apple_APFS_Container","APFSPhysicalStores":[{"DeviceIdentifier":"disk5s2"}],"APFSVolumes":[{"DeviceIdentifier":"disk6s1","VolumeName":"Daten","Size":500000000000}],"Partitions":[]}`

func readDarwinFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/darwin/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// darwinList baut eine "diskutil list"-Ausgabe aus den Eintraegen.
func darwinList(whole []string, entries ...string) []byte {
	return []byte(`{"WholeDisks":["` + strings.Join(whole, `","`) + `"],"AllDisksAndPartitions":[` + strings.Join(entries, ",") + `]}`)
}

func mustParseDiskutil(t *testing.T, list []byte, infos map[string][]byte, root []byte) []Drive {
	t.Helper()
	drives, err := ParseDiskutil(list, infos, root)
	if err != nil {
		t.Fatalf("ParseDiskutil: %v", err)
	}
	return drives
}

func TestDiskutilHidesThePhysicalStoreOfRoot(t *testing.T) {
	list := darwinList([]string{"disk0", "disk4"}, darwinDisk0Entry, darwinUsbEntry)
	infos := map[string][]byte{
		"disk0": readDarwinFixture(t, "info-disk0.json"),
		"disk4": readDarwinFixture(t, "info-usb.json"),
	}
	drives := mustParseDiskutil(t, list, infos, readDarwinFixture(t, "info-root.json"))
	if got := drivePaths(drives); !equalStrings(got, []string{"/dev/disk4"}) {
		t.Fatalf("got %v, want [/dev/disk4]", got)
	}
}

func TestDiskutilRamDiskIsInternal(t *testing.T) {
	list := darwinList([]string{"disk7"}, darwinRamDiskEntry)
	infos := map[string][]byte{"disk7": readDarwinFixture(t, "info-ramdisk.json")}
	drives := mustParseDiskutil(t, list, infos, readDarwinFixture(t, "info-root.json"))
	if len(drives) != 1 {
		t.Fatalf("got %d drives, want 1: %v", len(drives), drivePaths(drives))
	}
	d := drives[0]
	if d.Removable {
		t.Errorf("RAM disk is removable, want internal")
	}
	if d.Transport != "image" {
		t.Errorf("Transport = %q, want image", d.Transport)
	}
}

func TestDiskutilUsbStickIsRemovable(t *testing.T) {
	list := darwinList([]string{"disk4"}, darwinUsbEntry)
	infos := map[string][]byte{"disk4": readDarwinFixture(t, "info-usb.json")}
	drives := mustParseDiskutil(t, list, infos, readDarwinFixture(t, "info-root.json"))
	if len(drives) != 1 {
		t.Fatalf("got %d drives, want 1: %v", len(drives), drivePaths(drives))
	}
	d := drives[0]
	if !d.Removable || d.Transport != "usb" {
		t.Errorf("Removable = %v, Transport = %q, want true and usb", d.Removable, d.Transport)
	}
	if d.Model != "SanDisk Ultra" {
		t.Errorf("Model = %q, want SanDisk Ultra", d.Model)
	}
	if len(d.Partitions) != 1 || d.Partitions[0].Label != "STICK" {
		t.Errorf("Partitions = %+v, want one partition labelled STICK", d.Partitions)
	}
}

func TestDiskutilExternalApfsDiskIsRemovable(t *testing.T) {
	list := darwinList([]string{"disk5"}, darwinExternalDiskEntry, darwinExternalContainerEntry)
	infos := map[string][]byte{"disk5": readDarwinFixture(t, "info-external-apfs.json")}
	drives := mustParseDiskutil(t, list, infos, readDarwinFixture(t, "info-root.json"))
	if len(drives) != 1 {
		t.Fatalf("got %d drives, want 1: %v", len(drives), drivePaths(drives))
	}
	d := drives[0]
	if !d.Removable {
		t.Errorf("external APFS disk is not removable")
	}
	found := false
	for _, p := range d.Partitions {
		if p.Label == "Daten" {
			found = true
		}
	}
	if !found {
		t.Errorf("Partitions = %+v, want the container volume Daten", d.Partitions)
	}
}

func TestDiskutilDiskWithoutInfoIsHidden(t *testing.T) {
	list := darwinList([]string{"disk4", "disk5"}, darwinUsbEntry, darwinExternalDiskEntry)
	infos := map[string][]byte{"disk4": readDarwinFixture(t, "info-usb.json")}
	drives := mustParseDiskutil(t, list, infos, readDarwinFixture(t, "info-root.json"))
	if got := drivePaths(drives); !equalStrings(got, []string{"/dev/disk4"}) {
		t.Fatalf("got %v, want [/dev/disk4]", got)
	}
}

func TestDiskutilRecordedRunner(t *testing.T) {
	list := readDarwinFixture(t, "list-physical.json")
	infos := map[string][]byte{"disk0": readDarwinFixture(t, "info-disk0.json")}
	drives := mustParseDiskutil(t, list, infos, readDarwinFixture(t, "info-root.json"))
	if len(drives) != 0 {
		t.Fatalf("got %v, want no drives", drivePaths(drives))
	}
}

func TestDiskutilFailsWithoutRootParent(t *testing.T) {
	list := darwinList([]string{"disk4"}, darwinUsbEntry)
	infos := map[string][]byte{"disk4": readDarwinFixture(t, "info-usb.json")}
	root := []byte(`{"APFSContainerReference":"","Internal":true}`)
	if _, err := ParseDiskutil(list, infos, root); err == nil {
		t.Fatal("ParseDiskutil without ParentWholeDisk: want error")
	}
}

func TestDiskutilFailsWithoutPhysicalStore(t *testing.T) {
	list := darwinList([]string{"disk4"}, darwinUsbEntry)
	infos := map[string][]byte{"disk4": readDarwinFixture(t, "info-usb.json")}
	root := []byte(`{"ParentWholeDisk":"disk2","APFSContainerReference":"disk2","Internal":true}`)
	if _, err := ParseDiskutil(list, infos, root); err == nil {
		t.Fatal("ParseDiskutil without any physical store: want error")
	}
}

func TestDiskutilMissingInternalIsNotRemovable(t *testing.T) {
	entry := `{"DeviceIdentifier":"disk4","Size":8000000000,"Content":"","Partitions":[]}`
	info := []byte(`{"ParentWholeDisk":"disk4","MediaName":"Test Disk","TotalSize":8000000000,"BusProtocol":"SATA","Removable":false,"RemovableMedia":false}`)
	list := darwinList([]string{"disk4"}, entry)
	drives := mustParseDiskutil(t, list, map[string][]byte{"disk4": info}, readDarwinFixture(t, "info-root.json"))
	if len(drives) != 1 {
		t.Fatalf("got %d drives, want 1: %v", len(drives), drivePaths(drives))
	}
	if drives[0].Removable {
		t.Errorf("disk without Internal key is removable, want internal")
	}
}

func TestMergeContainersAddsOnlyApfsContainers(t *testing.T) {
	physical := readDarwinFixture(t, "list-physical.json")
	all := darwinList([]string{"disk0"},
		darwinDisk0Entry,
		darwinExternalContainerEntry,
		darwinRamDiskEntry,
	)
	merged, err := mergeContainers(physical, all)
	if err != nil {
		t.Fatalf("mergeContainers: %v", err)
	}
	var doc dutilList
	if err := json.Unmarshal(merged, &doc); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range doc.AllDisksAndPartitions {
		ids = append(ids, e.DeviceIdentifier)
	}
	if !equalStrings(ids, []string{"disk0", "disk6"}) {
		t.Fatalf("merged entries = %v, want [disk0 disk6]", ids)
	}
	if !equalStrings(doc.WholeDisks, []string{"disk0"}) {
		t.Fatalf("WholeDisks = %v, want [disk0]", doc.WholeDisks)
	}
}
