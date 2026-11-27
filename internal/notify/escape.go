// SPDX-License-Identifier: GPL-2.0-or-later

package notify

import "strings"

// markupEscaper rewrites the characters Plasma's notification body treats as
// markup. "&" is handled in the same pass, so existing entities are escaped
// rather than interpreted.
var markupEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

// EscapeMarkup makes s safe for a notification body, which renders a subset
// of HTML: & < > " and ' become entities.
func EscapeMarkup(s string) string { return markupEscaper.Replace(s) }
