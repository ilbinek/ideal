package agentaddon

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// A PBO is the game's archive format for add-ons. Only the plain form is
// written here: no compression, no encryption. The layout, as documented on
// the Bohemia Interactive wiki:
//
//	header entries, each:  name\0  packing  originalSize  reserved  timestamp  dataSize   (uint32, little-endian)
//	  the first entry has an empty name and the packing "Vers"; it is followed
//	  by properties as  key\0 value\0 …  and a closing \0
//	  the last entry has an empty name and all zeros
//	the files' bytes, in the order of their entries
//	\0 and the SHA-1 of everything before it

const packingVersion = 0x56657273 // "Vers"

type pboFile struct {
	// Name is the path inside the archive, with backslashes.
	Name string
	Data []byte
}

func writeEntry(b *bytes.Buffer, name string, packing, size uint32) {
	b.WriteString(name)
	b.WriteByte(0)
	for _, v := range []uint32{packing, size, 0, 0, size} {
		_ = binary.Write(b, binary.LittleEndian, v)
	}
}

// writePBO packs files under a prefix: the path the game mounts them at, so
// that \prefix\name finds them. The same input gives the same bytes: entries
// are sorted and carry no time.
func writePBO(prefix string, files []pboFile) ([]byte, error) {
	sorted := append([]pboFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name) })

	var b bytes.Buffer
	writeEntry(&b, "", packingVersion, 0)
	for _, kv := range [][2]string{{"prefix", prefix}} {
		b.WriteString(kv[0])
		b.WriteByte(0)
		b.WriteString(kv[1])
		b.WriteByte(0)
	}
	b.WriteByte(0)

	seen := map[string]bool{}
	for _, f := range sorted {
		key := strings.ToLower(f.Name)
		if f.Name == "" || strings.ContainsAny(f.Name, "/\x00") || seen[key] {
			return nil, fmt.Errorf("bad or repeated file name %q", f.Name)
		}
		seen[key] = true
		writeEntry(&b, f.Name, 0, uint32(len(f.Data)))
	}
	writeEntry(&b, "", 0, 0)
	for _, f := range sorted {
		b.Write(f.Data)
	}

	sum := sha1.Sum(b.Bytes())
	b.WriteByte(0)
	b.Write(sum[:])
	return b.Bytes(), nil
}

// readPBO unpacks what writePBO wrote, checking the checksum. It exists to
// test the writer against the format, read the other way.
func readPBO(data []byte) (properties map[string]string, files []pboFile, err error) {
	if len(data) < 21 {
		return nil, nil, errors.New("too short for a PBO")
	}
	body, tail := data[:len(data)-21], data[len(data)-21:]
	if sum := sha1.Sum(body); tail[0] != 0 || !bytes.Equal(tail[1:], sum[:]) {
		return nil, nil, errors.New("checksum does not match")
	}

	pos := 0
	cstring := func() (string, error) {
		end := bytes.IndexByte(body[pos:], 0)
		if end < 0 {
			return "", errors.New("unterminated string")
		}
		s := string(body[pos : pos+end])
		pos += end + 1
		return s, nil
	}
	u32 := func() (uint32, error) {
		if pos+4 > len(body) {
			return 0, errors.New("truncated header")
		}
		v := binary.LittleEndian.Uint32(body[pos:])
		pos += 4
		return v, nil
	}

	type entry struct {
		name string
		size uint32
	}
	var entries []entry
	properties = map[string]string{}
	for first := true; ; first = false {
		name, err := cstring()
		if err != nil {
			return nil, nil, err
		}
		var fields [5]uint32
		for i := range fields {
			if fields[i], err = u32(); err != nil {
				return nil, nil, err
			}
		}
		if first {
			if name != "" || fields[0] != packingVersion {
				return nil, nil, errors.New("no properties entry at the start")
			}
			for {
				key, err := cstring()
				if err != nil {
					return nil, nil, err
				}
				if key == "" {
					break
				}
				value, err := cstring()
				if err != nil {
					return nil, nil, err
				}
				properties[key] = value
			}
			continue
		}
		if name == "" {
			break
		}
		if fields[0] != 0 || fields[1] != fields[4] {
			return nil, nil, fmt.Errorf("%s is not stored plainly", name)
		}
		entries = append(entries, entry{name, fields[4]})
	}
	for _, e := range entries {
		if pos+int(e.size) > len(body) {
			return nil, nil, fmt.Errorf("%s runs past the end", e.name)
		}
		files = append(files, pboFile{Name: e.name, Data: body[pos : pos+int(e.size)]})
		pos += int(e.size)
	}
	if pos != len(body) {
		return nil, nil, errors.New("bytes left over after the last file")
	}
	return properties, files, nil
}
