//go:build !linux

package agent

// walkCronSources finds nothing off Linux: the cron answer is empty and the
// cron feature unavailable.
func walkCronSources(string, cronWalk) {}
