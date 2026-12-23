package validate

import (
	"errors"
	"net/netip"
	"strings"
)

// The widest ranges an Administrator may ban or trust.
const (
	widestIPv4 = 16
	widestIPv6 = 32
)

// mappedIPv4 holds the IPv4 addresses written as IPv6 (::ffff:192.0.2.7).
var mappedIPv4 = netip.MustParsePrefix("::ffff:0:0/96")

// AddressRange is an IP address or a range of them, in the one form Marineris
// compares, stores and shows: host bits cleared, IPv4 written as IPv4, an
// address without its length. Two of them are the same when they are ==.
type AddressRange struct{ prefix netip.Prefix }

// ParseAddressRange reads an address ("192.0.2.7") or a range
// ("192.0.2.0/24"), in any form, and returns its canonical one. It says
// nothing of its width: see CheckWidth.
func ParseAddressRange(s string) (AddressRange, error) {
	invalid := errors.New("must be an IP address (192.0.2.7) or a range (192.0.2.0/24)")
	var p netip.Prefix
	if strings.Contains(s, "/") {
		var err error
		if p, err = netip.ParsePrefix(s); err != nil {
			return AddressRange{}, invalid
		}
	} else {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return AddressRange{}, invalid
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	if p.Addr().Is4In6() && p.Bits() >= mappedIPv4.Bits() {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-mappedIPv4.Bits())
	}
	return AddressRange{p.Masked()}, nil
}

// String is the canonical form; "" for the zero value.
func (r AddressRange) String() string {
	switch {
	case !r.prefix.IsValid():
		return ""
	case r.prefix.IsSingleIP():
		return r.prefix.Addr().String()
	}
	return r.prefix.String()
}

// IsRange tells a range from a single address.
func (r AddressRange) IsRange() bool { return r.prefix.IsValid() && !r.prefix.IsSingleIP() }

// Overlaps tells whether an address belongs to both. IPv4 and IPv6 never
// overlap.
func (r AddressRange) Overlaps(other AddressRange) bool { return r.prefix.Overlaps(other.prefix) }

// Covers tells whether every address of other belongs to r.
func (r AddressRange) Covers(other AddressRange) bool {
	return r.Overlaps(other) && r.prefix.Bits() <= other.prefix.Bits()
}

// CheckWidth refuses a range too wide to be banned or trusted: a typing
// mistake must not reach a large part of the internet.
func (r AddressRange) CheckWidth() error {
	switch {
	case !r.prefix.IsValid():
		return errors.New("is required")
	case r.prefix.Addr().Is4() && r.prefix.Bits() < widestIPv4:
		return errors.New("is too wide: at most a /16")
	case r.prefix.Addr().Is6() && r.prefix.Bits() < widestIPv6:
		return errors.New("is too wide: at most a /32 for IPv6")
	case r.prefix.Overlaps(mappedIPv4):
		return errors.New("holds IPv4 addresses written as IPv6: write it as an IPv4 range")
	}
	return nil
}
