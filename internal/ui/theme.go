package ui

// Theme has all colors.
type Theme struct {
	Name                                                                   string
	Page, Side, Raised, Select, Over, Edge, Ink                            Color
	Text, Soft, Low, Faint, Accent, Blue, Violet, Green, Yellow, Red, Cyan Color
	Mine, Theirs, MineLine, Link, Shade                                    Color
	People                                                                 []Color
}

var Themes = []*Theme{
	{Name: "Blue Hour", Page: None, Side: None, Raised: 0x222c4a, Select: 0x2a3560, Over: 0x182140, Edge: 0x2f3b61, Ink: 0x0b1020,
		Text: 0xdde4f5, Soft: 0x9aa7c7, Low: 0x7785a6, Faint: 0x56648c, Accent: 0xff6fb5, Blue: 0x6ea8ff, Violet: 0xb084f0, Green: 0x7fd6a0, Yellow: 0xf0dc82, Red: 0xff6b7d, Cyan: 0x6fd6e8,
		Mine: 0x3d2c5e, Theirs: 0x1b2442, MineLine: 0xb084f0, Link: 0x8fbcff, Shade: 0x0b1020,
		People: []Color{0xff9ccd, 0x6ea8ff, 0xb084f0, 0x6fd6e8, 0x7fd6a0, 0xf0dc82, 0x9cc4ff, 0xcdb2f7}},
	{Name: "Classic", Page: None, Side: None, Raised: 0x202c33, Select: 0x2a3942, Over: 0x182229, Edge: 0x2a3942, Ink: 0x0b141a,
		Text: 0xe9edef, Soft: 0xaebac1, Low: 0x8696a0, Faint: 0x667781, Accent: 0x25d366, Blue: 0x53bdeb, Violet: 0xa791ff, Green: 0x25d366, Yellow: 0xffd279, Red: 0xf15c6d, Cyan: 0x53bdeb,
		Mine: 0x005c4b, Theirs: 0x202c33, MineLine: 0x06cf9c, Link: 0x53bdeb, Shade: 0x0b141a,
		People: []Color{0x25d366, 0x53bdeb, 0xffd279, 0xa791ff, 0xf15c6d, 0x06cf9c, 0xff9a76, 0x7f66ff}},
	{Name: "Light", Page: 0xf7f8fc, Side: 0xf7f8fc, Raised: 0xe3e8f5, Select: 0xd5dcf2, Over: 0xedf0f9, Edge: 0xc3cade, Ink: 0xffffff,
		Text: 0x1f2540, Soft: 0x4a5478, Low: 0x6d7899, Faint: 0x9aa4c0, Accent: 0xc93a82, Blue: 0x2f66c9, Violet: 0x7747bd, Green: 0x23804f, Yellow: 0x8a6d00, Red: 0xc2334a, Cyan: 0x17798c,
		Mine: 0xf3dcec, Theirs: 0xe6ebf7, MineLine: 0xc93a82, Link: 0x2f66c9, Shade: 0xf7f8fc,
		People: []Color{0xc93a82, 0x2f66c9, 0x7747bd, 0x17798c, 0x23804f, 0x8a6d00, 0x4d74a8, 0x9c4f9f}},
}

func (t *Theme) person(jid string) Color {
	h := uint32(2166136261)
	for i := 0; i < len(jid); i++ {
		h = (h ^ uint32(jid[i])) * 16777619
	}
	return t.People[h%uint32(len(t.People))]
}
