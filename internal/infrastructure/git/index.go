package git

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
)

// hiddenFileFromIndex scans a git v2/v3 binary index directly for entries with
// the assume-unchanged (0x8000) or skip-worktree (extended 0x4000) flag set
// whose file still exists on disk. Returns ok=false for unsupported versions,
// split-index files, SHA-256 indexes, or corrupt data so callers can fall back
// to `git ls-files -v -z`.
func hiddenFileFromIndex(indexPath, worktreePath string) (path string, ok bool) {
	data, err := os.ReadFile(indexPath)
	if err != nil || len(data) < 32 {
		return "", false
	}
	if string(data[:4]) != "DIRC" {
		return "", false
	}
	version := binary.BigEndian.Uint32(data[4:8])
	if version != 2 && version != 3 {
		return "", false
	}
	count := binary.BigEndian.Uint32(data[8:12])
	end := len(data) - 20 // trailing SHA-1 checksum
	off := 12

	for range count {
		entryStart := off
		if off+62 > end {
			return "", false
		}
		flags := binary.BigEndian.Uint16(data[off+60 : off+62])
		assumeUnchanged := flags&0x8000 != 0
		extended := flags&0x4000 != 0
		skipWorktree := false
		nameStart := off + 62
		if extended {
			if version < 3 || nameStart+2 > end {
				return "", false
			}
			extFlags := binary.BigEndian.Uint16(data[nameStart : nameStart+2])
			skipWorktree = extFlags&0x4000 != 0
			nameStart += 2
		}
		nul := bytes.IndexByte(data[nameStart:end], 0)
		if nul < 0 {
			return "", false
		}
		if assumeUnchanged || skipWorktree {
			name := string(data[nameStart : nameStart+nul])
			if exists(filepath.Join(worktreePath, name)) {
				return name, true
			}
		}
		entryLen := (nameStart + nul + 1) - entryStart
		off = entryStart + ((entryLen + 7) &^ 7)
	}

	// Walk extensions to verify this is a standard SHA-1 non-split index.
	for off < end {
		if off+8 > end {
			return "", false
		}
		sig := string(data[off : off+4])
		if sig == "link" { // split-index: real entries may live in sharedindex
			return "", false
		}
		extSize := int(binary.BigEndian.Uint32(data[off+4 : off+8]))
		if extSize < 0 || off+8+extSize > end {
			return "", false
		}
		off += 8 + extSize
	}
	if off != end {
		return "", false
	}
	return "", true
}
