package prompt

import _ "embed"

// Base is the start of every session's system prompt. It holds no ids, times or paths, so it is the same for every
// session.
//
//go:embed base.md
var Base string
