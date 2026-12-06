package verifier

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"net/mail"
	"strings"
	"unicode/utf8"
)

const (
	openPGPTagPublicKey = 6
	openPGPTagUserID    = 13
)

// extractOpenPGPUserIDs parses Tag 13 User ID strings from either ASCII-armored
// OpenPGP blocks (e.g. github.com/{handle}.gpg, VKS, Proton PKS) or binary WKD packets.
func extractOpenPGPUserIDs(raw []byte) []string {
	pktBytes := raw
	if bytes.Contains(raw, []byte("BEGIN PGP PUBLIC KEY BLOCK")) {
		decoded := decodeASCIIArmorPGP(raw)
		if len(decoded) == 0 {
			return nil
		}
		pktBytes = decoded
	}
	return walkOpenPGPUserIDPackets(pktBytes)
}

func decodeASCIIArmorPGP(raw []byte) []byte {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	startMarker := "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	endMarker := "-----END PGP PUBLIC KEY BLOCK-----"

	out := make([]byte, 0, len(s))
	for {
		beginIdx := strings.Index(s, startMarker)
		if beginIdx < 0 {
			break
		}
		rest := s[beginIdx+len(startMarker):]
		blankIdx := strings.Index(rest, "\n\n")
		if blankIdx < 0 {
			break
		}
		body := rest[blankIdx+2:]
		endIdx := strings.Index(body, endMarker)
		if endIdx < 0 {
			break
		}
		armorBlock := body[:endIdx]
		s = body[endIdx+len(endMarker):]

		var b64 strings.Builder
		for _, line := range strings.Split(armorBlock, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "=") {
				// Skip blank lines and RFC 4880 CRC-24 checksum (=xxxx).
				continue
			}
			b64.WriteString(trimmed)
		}
		if decoded, err := base64.StdEncoding.DecodeString(b64.String()); err == nil {
			out = append(out, decoded...)
		}
	}
	return out
}

func walkOpenPGPUserIDPackets(data []byte) []string {
	var userIDs []string
	seen := make(map[string]bool)
	pos := 0
	// Bound packet iteration cleanly against malformed inputs.
	for steps := 0; pos < len(data) && steps < 256; steps++ {
		hdr := data[pos]
		if (hdr & 0x80) == 0 {
			break
		}
		pos++

		var tag int
		var bodyLen int
		if (hdr & 0x40) == 0 {
			// RFC 4880 Section 4.2.1: Old Packet Format
			tag = int((hdr >> 2) & 0x0F)
			lenType := hdr & 0x03
			switch lenType {
			case 0:
				if pos+1 > len(data) {
					return userIDs
				}
				bodyLen = int(data[pos])
				pos++
			case 1:
				if pos+2 > len(data) {
					return userIDs
				}
				bodyLen = int(binary.BigEndian.Uint16(data[pos : pos+2]))
				pos += 2
			case 2:
				if pos+4 > len(data) {
					return userIDs
				}
				bodyLen = int(binary.BigEndian.Uint32(data[pos : pos+4]))
				pos += 4
			default:
				bodyLen = len(data) - pos
			}
		} else {
			// RFC 4880 Section 4.2.2: New Packet Format
			tag = int(hdr & 0x3F)
			if pos >= len(data) {
				break
			}
			l := int(data[pos])
			pos++
			switch {
			case l < 192:
				bodyLen = l
			case l <= 223:
				if pos >= len(data) {
					return userIDs
				}
				next := int(data[pos])
				pos++
				bodyLen = ((l - 192) << 8) + next + 192
			case l == 255:
				if pos+4 > len(data) {
					return userIDs
				}
				bodyLen = int(binary.BigEndian.Uint32(data[pos : pos+4]))
				pos += 4
			default:
				// Partial body lengths are invalid for User IDs.
				return userIDs
			}
		}

		if bodyLen < 0 || pos+bodyLen > len(data) {
			break
		}
		pktBody := data[pos : pos+bodyLen]
		pos += bodyLen

		if tag == openPGPTagUserID && len(pktBody) > 0 && len(pktBody) <= 512 && utf8.Valid(pktBody) {
			uid := strings.TrimSpace(string(pktBody))
			if uid != "" && !seen[uid] {
				seen[uid] = true
				userIDs = append(userIDs, uid)
			}
		}
	}
	return userIDs
}

// extractMatchingPGPEmail parses OpenPGP Tag 13 User IDs for corporate emails on target domain.
func extractMatchingPGPEmail(raw []byte, domain string) (matchedAddr, uidName string) {
	domainSuffix := "@" + strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	for _, uid := range extractOpenPGPUserIDs(raw) {
		addr := ""
		name := ""
		if parsed, err := mail.ParseAddress(uid); err == nil && parsed.Address != "" {
			addr = strings.ToLower(strings.TrimSpace(parsed.Address))
			name = strings.TrimSpace(parsed.Name)
		} else if em := metaEmailRegex.FindString(uid); em != "" {
			addr = strings.ToLower(strings.TrimSpace(em))
		}
		if isValidCorporateEmail(addr, domainSuffix) {
			return addr, name
		}
	}
	return "", ""
}

func pgpMatchesCandidateEmail(raw []byte, candidateEmail string) bool {
	uids := extractOpenPGPUserIDs(raw)
	if len(uids) == 0 {
		// Binary WKD response may contain Tag 6 public key only without inline Tag 13 in first block;
		// keep structural Tag 6 validity if no conflicting User IDs exist.
		return len(raw) > 64 && ((raw[0]&0xFC) == 0x98 || raw[0] == 0xC6)
	}
	target := strings.ToLower(strings.TrimSpace(candidateEmail))
	for _, uid := range uids {
		if parsed, err := mail.ParseAddress(uid); err == nil {
			if strings.EqualFold(strings.TrimSpace(parsed.Address), target) {
				return true
			}
		}
		if strings.Contains(strings.ToLower(uid), target) {
			return true
		}
	}
	return false
}
