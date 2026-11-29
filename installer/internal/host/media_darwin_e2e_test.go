//go:build darwin && mediae2e

package host

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/media"
)

// Der Test laeuft nur auf dem macOS-Wegwerf-Runner des Workflows
// installer-macos-media.yml. EN_MAC_RAMDISK zeigt auf eine RAM-Disk
// (Disk-Image), auf die der Imager schreibt. Auf jedem anderen Rechner
// wird der Test uebersprungen.
var macRAMDiskRE = regexp.MustCompile(`^/dev/disk[0-9]+$`)

// macDiskInfo liest "diskutil info -plist <target>" als JSON-Objekt.
func macDiskInfo(ctx context.Context, target string) (map[string]any, error) {
	plist, err := exec.CommandContext(ctx, "diskutil", "info", "-plist", target).Output()
	if err != nil {
		return nil, fmt.Errorf("diskutil info %s: %w", target, err)
	}
	cmd := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", "-")
	cmd.Stdin = bytes.NewReader(plist)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("plutil: %w", err)
	}
	var info map[string]any
	if err := json.Unmarshal(out, &info); err != nil {
		return nil, fmt.Errorf("diskutil info %s: %w", target, err)
	}
	return info, nil
}

// macWholeDiskRE holt die ganze Platte aus einer Kennung wie disk0s2.
var macWholeDiskRE = regexp.MustCompile(`^(disk[0-9]+)`)

func TestMacMediaEndToEnd(t *testing.T) {
	dev := os.Getenv("EN_MAC_RAMDISK")
	if dev == "" {
		t.Skip("EN_MAC_RAMDISK ist nicht gesetzt, der Test laeuft nur auf dem macOS-Runner")
	}
	if !macRAMDiskRE.MatchString(dev) {
		t.Fatalf("EN_MAC_RAMDISK = %q, erwartet /dev/diskN", dev)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	// Sicherheitsnetz: nur ein Disk-Image darf beschrieben werden.
	ramInfo, err := macDiskInfo(ctx, dev)
	if err != nil {
		t.Fatal(err)
	}
	if bus, _ := ramInfo["BusProtocol"].(string); bus != "Disk Image" {
		t.Fatalf("%s hat BusProtocol %q, erwartet \"Disk Image\", Abbruch ohne Schreiben", dev, bus)
	}

	// (1) Imager finden, Version mindestens 2.0.12.
	imager, ok := media.LocateMacImager()
	if !ok {
		t.Fatal("Raspberry Pi Imager nicht gefunden")
	}
	t.Logf("Imager %s, Version %s", imager.Path, imager.Version)
	if imager.TooOld() {
		t.Fatalf("Imager-Version %s ist zu alt, mindestens 2.0.12 noetig", imager.Version)
	}

	// (2) Die Liste der Wechselmedien enthaelt weder die RAM-Disk noch eine Systemplatte.
	drives, err := media.ListDrives(ctx)
	if err != nil {
		t.Fatalf("ListDrives: %v", err)
	}
	for _, d := range media.Visible(drives, true) {
		if d.Path == dev {
			t.Fatalf("die RAM-Disk %s steht in der Platten-Liste", dev)
		}
	}
	rootInfo, err := macDiskInfo(ctx, "/")
	if err != nil {
		t.Fatal(err)
	}
	systemDisks := []string{}
	if parent, _ := rootInfo["ParentWholeDisk"].(string); parent != "" {
		systemDisks = append(systemDisks, parent)
	}
	if stores, _ := rootInfo["APFSPhysicalStores"].([]any); stores != nil {
		for _, s := range stores {
			entry, _ := s.(map[string]any)
			id, _ := entry["APFSPhysicalStore"].(string)
			if m := macWholeDiskRE.FindStringSubmatch(id); m != nil {
				systemDisks = append(systemDisks, m[1])
			}
		}
	}
	if len(systemDisks) == 0 {
		t.Fatal("diskutil info / nennt keine Systemplatte")
	}
	for _, d := range media.Visible(drives, true) {
		if slices.Contains(systemDisks, strings.TrimPrefix(d.Path, "/dev/")) {
			t.Fatalf("Systemplatte %s steht in der Platten-Liste", d.Path)
		}
	}

	// (3) Ein 64-MiB-Testimage mit Zufall schreiben.
	dir := t.TempDir()
	small := filepath.Join(dir, "small.img")
	smallData := make([]byte, 64<<20)
	if _, err := io.ReadFull(rand.Reader, smallData); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(small, smallData, 0o600); err != nil {
		t.Fatal(err)
	}
	phases, code := runMacImager(ctx, t, imager, small, dev, nil)
	for _, want := range []media.Phase{media.PhaseAuthorizing, media.PhaseAuthorized, media.PhaseWrite, media.PhaseDone} {
		if !slices.Contains(phases, want) {
			t.Fatalf("Phase %q fehlt im Imager-Output, gesehen: %v", want, phases)
		}
	}
	if code != 0 {
		t.Fatalf("Imager beendet mit Exitcode %d", code)
	}

	// (4) Die RAM-Disk beginnt mit dem Testimage.
	got, err := exec.CommandContext(ctx, "sudo", "-n", "dd", "if="+dev, "bs=1048576", "count=64").Output()
	if err != nil {
		t.Fatalf("dd von %s: %v", dev, err)
	}
	if !bytes.Equal(got, smallData) {
		t.Fatalf("die ersten 64 MiB von %s stimmen nicht mit dem Testimage ueberein", dev)
	}

	// (5) Ein 1-GiB-Image wird beim ersten write abgebrochen.
	big := filepath.Join(dir, "big.img")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, 1<<30); err != nil {
		t.Fatal(err)
	}
	abortCtx, abort := context.WithCancel(ctx)
	defer abort()
	start := time.Time{}
	phases, code = runMacImager(abortCtx, t, imager, big, dev, func(p media.Progress) {
		if p.Phase == media.PhaseWrite && start.IsZero() {
			start = time.Now()
			abort()
		}
	})
	if start.IsZero() {
		t.Fatalf("kein write vor dem Ende des Imagers, gesehen: %v", phases)
	}
	if code == 0 {
		t.Fatal("der abgebrochene Imager meldet Exitcode 0")
	}
	if took := time.Since(start); took >= 5*time.Second {
		t.Fatalf("Abbruch brauchte %s, erwartet unter 5 s", took)
	}
	if err := exec.CommandContext(ctx, "pgrep", "-x", "rpi-imager").Run(); err == nil {
		t.Fatal("nach dem Abbruch laeuft noch ein rpi-imager-Prozess")
	}
}

// runMacImager startet den Imager wie der Installer und liest die Ausgabe.
// onProgress (optional) sieht jedes erkannte Ereignis. Die Ausgabe wird bis
// zum Ende gelesen, bevor der Exitcode steht, damit der erste write ankommt.
func runMacImager(ctx context.Context, t *testing.T, im media.Imager, image, drive string, onProgress func(media.Progress)) ([]media.Phase, int) {
	t.Helper()
	args := []string{"--cli", "--disable-eject", "--enable-writing-system-drives", image, drive}
	out, wait, err := mediaRunner(ctx, im.Path, args...)
	if err != nil {
		t.Fatalf("Imager starten: %v", err)
	}
	var phases []media.Phase
	err = media.ParseImagerOutput(bufio.NewReader(out), func(p media.Progress) {
		if !slices.Contains(phases, p.Phase) {
			phases = append(phases, p.Phase)
		}
		if onProgress != nil {
			onProgress(p)
		}
	})
	if err != nil {
		t.Fatalf("Imager-Ausgabe lesen: %v", err)
	}
	code, err := wait()
	if err != nil {
		t.Fatalf("Imager warten: %v", err)
	}
	return phases, code
}
