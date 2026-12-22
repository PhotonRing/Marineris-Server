package validate

import "net/netip"

// specialRanges hold no visitor from the internet: a Ban there would refuse
// the home network, or Marineris's own containers. The first that matches is
// named, so the general ones come last. The ranges of documentation examples
// (192.0.2.0/24, 2001:db8::/32) are left out: banning them harms nobody.
var specialRanges = []struct {
	prefix netip.Prefix
	use    string
}{
	{netip.MustParsePrefix("10.0.0.0/8"), "private networks"},
	{netip.MustParsePrefix("172.16.0.0/12"), "private networks"},
	{netip.MustParsePrefix("192.168.0.0/16"), "private networks"},
	{netip.MustParsePrefix("127.0.0.0/8"), "this server itself"},
	{netip.MustParsePrefix("169.254.0.0/16"), "link-local addresses"},
	{netip.MustParsePrefix("100.64.0.0/10"), "networks shared behind a provider or a VPN"},
	{netip.MustParsePrefix("0.0.0.0/8"), "addresses without a host"},
	{netip.MustParsePrefix("192.0.0.0/24"), "protocol assignments"},
	{netip.MustParsePrefix("198.18.0.0/15"), "network tests"},
	{netip.MustParsePrefix("224.0.0.0/4"), "multicast"},
	{netip.MustParsePrefix("240.0.0.0/4"), "reserved addresses"},
	{netip.MustParsePrefix("::1/128"), "this server itself"},
	{netip.MustParsePrefix("::/128"), "addresses without a host"},
	{netip.MustParsePrefix("fc00::/7"), "private networks"},
	{netip.MustParsePrefix("fe80::/10"), "link-local addresses"},
	{netip.MustParsePrefix("ff00::/8"), "multicast"},
	// The internet's IPv6 addresses are all in 2000::/3: this is the rest.
	{netip.MustParsePrefix("::/3"), "addresses not used on the internet"},
	{netip.MustParsePrefix("4000::/2"), "addresses not used on the internet"},
	{netip.MustParsePrefix("8000::/1"), "addresses not used on the internet"},
}

// Special names the special range that r overlaps, with its use
// ("10.0.0.0/8 (private networks)"); "" when r is only public addresses.
func (r AddressRange) Special() string {
	for _, s := range specialRanges {
		if r.prefix.Overlaps(s.prefix) {
			return s.prefix.String() + " (" + s.use + ")"
		}
	}
	return ""
}
