// Package pigeon holds files that are built into the pigeon binary.
package pigeon

import _ "embed"

// Skill is the agent skill shipped with this version of pigeon.
//
//go:embed skills/pigeon/SKILL.md
var Skill []byte
