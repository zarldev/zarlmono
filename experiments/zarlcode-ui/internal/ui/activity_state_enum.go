package ui

//go:generate go run github.com/zarldev/goenums@v0.7.1-0.20261122185235-ff05cc677dc1 -interfaces text -f activity_state_enum.go

// activityState classifies tool and batch outcomes independently of their
// display text (for example, an exit code or an aggregate failure count).
type activityState int

const (
	unknown    activityState = iota // unknown
	running                         // running
	done                            // done
	failed                          // failed
	background                      // background
	skipped                         // skipped
)
