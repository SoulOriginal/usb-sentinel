// SPDX-License-Identifier: GPL-2.0-or-later

package rule

import (
	"errors"
	"strings"
)

// Target is the verdict a rule applies.
type Target string

// The three USBGuard targets.
const (
	TargetAllow  Target = "allow"
	TargetBlock  Target = "block"
	TargetReject Target = "reject"
)

// DeviceID is a vendor:product pair in lower-case hex; either part may be "*".
type DeviceID struct{ Vendor, Product string }

// Iface is a class:subclass:protocol triple in lower-case hex; subclass and
// protocol may be "*" (and so may the class when used as a pattern).
type Iface struct{ Class, Sub, Proto string }

// SetOp is the operator in front of a multi-valued attribute.
type SetOp string

// Set operators. The empty operator means OpEquals, as in USBGuard.
const (
	OpNone          SetOp = ""
	OpAllOf         SetOp = "all-of"
	OpOneOf         SetOp = "one-of"
	OpNoneOf        SetOp = "none-of"
	OpEquals        SetOp = "equals"
	OpEqualsOrdered SetOp = "equals-ordered"
	OpMatchAll      SetOp = "match-all"
)

// IfaceSet is the value of with-interface: an optional operator and the
// listed interface patterns.
type IfaceSet struct {
	Op    SetOp
	Items []Iface
}

// Rule is a parsed USBGuard rule. Attributes the rule does not carry are nil.
type Rule struct {
	Target                                               Target
	ID                                                   *DeviceID
	Serial, Name, Hash, ParentHash, ViaPort, ConnectType *string
	Interfaces                                           *IfaceSet
	// Unsupported lists, in text order, the keywords this package does not
	// model: "label", "if", and any attribute written with a set or an
	// operator that its field cannot hold (for example `serial one-of {...}`).
	Unsupported []string
}

// Sentinel errors of the package.
var (
	// ErrSyntax marks text that is not a rule this package can read.
	ErrSyntax = errors.New("rule syntax error")
	// ErrNoSerial: the device has no serial number to build a rule on.
	ErrNoSerial = errors.New("device has no serial number")
	// ErrController: the device is a USB root hub.
	ErrController = errors.New("device is a USB controller")
	// ErrHasHID: the device exposes a HID interface.
	ErrHasHID = errors.New("device has a HID interface")
	// ErrUnknownInterfaces: the device's interface set is not fully modelled,
	// so a HID interface cannot be ruled out.
	ErrUnknownInterfaces = errors.New("device interfaces are unknown")
)

// Bits for the attributes seen so far, to reject duplicates.
const (
	seenID uint16 = 1 << iota
	seenSerial
	seenName
	seenHash
	seenParentHash
	seenViaPort
	seenInterface
	seenConnectType
	seenLabel
)

// operand describes what readOperand consumed besides the values themselves.
type operand struct {
	op     SetOp
	braces bool // values were written inside { }
	nested bool // the set contained operators or inner { } that we do not model
}

// plain reports whether the operand is a single bare value.
func (o operand) plain() bool { return o.op == OpNone && !o.braces && !o.nested }

type parser struct {
	scanner
	vals []token // depth-0 value tokens of the operand read last
}

// Parse reads one rule as printed by USBGuard (without a leading rule number).
// Errors wrap ErrSyntax and carry the byte offset of the problem.
func Parse(text string) (Rule, error) {
	p := parser{scanner: scanner{s: text}}

	tok, err := p.next()
	if err != nil {
		return Rule{}, err
	}

	r := Rule{}

	switch Target(tok.text) {
	case TargetAllow, TargetBlock, TargetReject:
		if tok.kind != tokWord {
			return Rule{}, p.errorf(tok.pos, "expected a target")
		}

		r.Target = Target(tok.text)
	default:
		return Rule{}, p.errorf(tok.pos, "unknown target")
	}

	var seen uint16

	for {
		tok, err = p.next()
		if err != nil {
			return Rule{}, err
		}

		if tok.kind == tokEOF {
			return r, nil
		}

		if tok.kind == tokWord && tok.text == "if" {
			// Conditions run to the end of the rule; they are not modelled.
			r.Unsupported = append(r.Unsupported, "if")

			return r, nil
		}

		if err = p.attribute(&r, &seen, tok); err != nil {
			return Rule{}, err
		}
	}
}

// keywordBits maps each attribute keyword to its "seen" bit.
var keywordBits = map[string]uint16{
	"id":                seenID,
	"serial":            seenSerial,
	"name":              seenName,
	"hash":              seenHash,
	"parent-hash":       seenParentHash,
	"via-port":          seenViaPort,
	"with-interface":    seenInterface,
	"with-connect-type": seenConnectType,
	"label":             seenLabel,
}

// attribute parses one `keyword operand` pair into r.
func (p *parser) attribute(r *Rule, seen *uint16, kw token) error {
	bit, known := keywordBits[kw.text]

	switch {
	case kw.kind != tokWord:
		return p.errorf(kw.pos, "expected an attribute keyword")
	case !known:
		return p.errorf(kw.pos, "unknown keyword")
	case *seen&bit != 0:
		return p.errorf(kw.pos, "duplicate attribute %q", kw.text)
	}

	*seen |= bit

	o, err := p.readOperand(kw)
	if err != nil {
		return err
	}

	switch bit {
	case seenID:
		return p.setID(r, kw, o)
	case seenInterface:
		return p.setInterfaces(r, kw, o)
	}

	if bit == seenLabel || !o.plain() {
		r.Unsupported = append(r.Unsupported, kw.text)

		return nil
	}

	return p.setString(r, bit, kw)
}

func (p *parser) setString(r *Rule, bit uint16, kw token) error {
	v := p.vals[0]
	if v.kind != tokString {
		return p.errorf(v.pos, "%s needs a quoted string", kw.text)
	}

	s := v.text

	switch bit {
	case seenSerial:
		r.Serial = &s
	case seenName:
		r.Name = &s
	case seenHash:
		r.Hash = &s
	case seenParentHash:
		r.ParentHash = &s
	case seenViaPort:
		r.ViaPort = &s
	default:
		r.ConnectType = &s
	}

	return nil
}

func (p *parser) setID(r *Rule, kw token, o operand) error {
	if !o.plain() {
		r.Unsupported = append(r.Unsupported, kw.text)

		return nil
	}

	v := p.vals[0]

	id, ok := parseDeviceID(v)
	if !ok {
		return p.errorf(v.pos, "bad device id")
	}

	r.ID = &id

	return nil
}

func (p *parser) setInterfaces(r *Rule, kw token, o operand) error {
	if o.nested {
		r.Unsupported = append(r.Unsupported, kw.text)

		return nil
	}

	set := &IfaceSet{Op: o.op}

	for _, v := range p.vals {
		it, ok := parseIface(v)
		if !ok {
			return p.errorf(v.pos, "bad interface")
		}

		set.Items = append(set.Items, it)
	}

	r.Interfaces = set

	return nil
}

var setOps = map[string]SetOp{
	"all-of":         OpAllOf,
	"one-of":         OpOneOf,
	"none-of":        OpNoneOf,
	"equals":         OpEquals,
	"equals-ordered": OpEqualsOrdered,
	"match-all":      OpMatchAll,
}

// setOpOf returns the operator that tok spells, if it is one.
func setOpOf(tok token) (SetOp, bool) {
	if tok.kind != tokWord {
		return OpNone, false
	}

	op, ok := setOps[tok.text]

	return op, ok
}

// readOperand reads `[operator] (value | "{" value... "}")` into p.vals. Only
// tokens at brace depth 0 are collected; deeper sets are skipped and flagged.
func (p *parser) readOperand(kw token) (operand, error) {
	var o operand

	p.vals = p.vals[:0]

	tok, err := p.next()
	if err != nil {
		return o, err
	}

	if op, ok := setOpOf(tok); ok {
		o.op = op

		if tok, err = p.next(); err != nil {
			return o, err
		}
	}

	if tok.kind == tokOpen {
		o.braces = true

		return o, p.readSet(&o)
	}

	if tok.kind == tokWord || tok.kind == tokString {
		p.vals = append(p.vals, tok)

		return o, nil
	}

	return o, p.errorf(tok.pos, "missing value for %q", kw.text)
}

// readSet consumes values up to the } that closes the set just opened.
func (p *parser) readSet(o *operand) error {
	depth := 0

	for {
		tok, err := p.next()
		if err != nil {
			return err
		}

		switch {
		case tok.kind == tokEOF:
			return p.errorf(tok.pos, "unterminated set")
		case tok.kind == tokOpen:
			depth++
			o.nested = true
		case tok.kind == tokClose && depth == 0:
			return nil
		case tok.kind == tokClose:
			depth--
		case depth > 0:
			continue
		default:
			if _, isOp := setOpOf(tok); isOp {
				o.nested = true

				continue
			}

			p.vals = append(p.vals, tok)
		}
	}
}

func parseDeviceID(t token) (DeviceID, bool) {
	if t.kind != tokWord {
		return DeviceID{}, false
	}

	v, pr, ok := strings.Cut(t.text, ":")
	if !ok || !hexField(v, 4) || !hexField(pr, 4) {
		return DeviceID{}, false
	}

	return DeviceID{Vendor: strings.ToLower(v), Product: strings.ToLower(pr)}, true
}

func parseIface(t token) (Iface, bool) {
	if t.kind != tokWord {
		return Iface{}, false
	}

	c, rest, ok := strings.Cut(t.text, ":")
	if !ok {
		return Iface{}, false
	}

	s, pr, ok := strings.Cut(rest, ":")
	if !ok || !hexField(c, 2) || !hexField(s, 2) || !hexField(pr, 2) {
		return Iface{}, false
	}

	return Iface{Class: strings.ToLower(c), Sub: strings.ToLower(s), Proto: strings.ToLower(pr)}, true
}

// hexField reports whether s is "*" or exactly n hex digits.
func hexField(s string, n int) bool {
	if s == "*" {
		return true
	}

	if len(s) != n {
		return false
	}

	for i := range len(s) {
		if _, ok := hexVal(s[i]); !ok {
			return false
		}
	}

	return true
}
