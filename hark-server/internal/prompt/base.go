package prompt

import (
	_ "embed"
	"strings"
)

// Base is the start of every session's system prompt. It holds no ids, times or paths, so it is the same for every
// session.
//
//go:embed base.md
var Base string

//go:embed commands.md
var commandsFile string

// Commands follows it in a top-level session's system prompt: the commands an agent needs most, with the synopses and
// summaries of hark GROUP --help. It is a copy, as the server has none of the commands.
var Commands = strings.TrimSuffix(commandsFile, "\n")
