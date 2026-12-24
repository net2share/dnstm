package updater

import "github.com/net2share/go-corelib/binman"

// ReleasesHook, set by tests, replaces the look at dnstm's releases on
// GitHub: the newest of a major version, and the newest of all.
var ReleasesHook func(repo string, major int) (ofMajor, newest *binman.GitHubRelease, err error)

// SelfUpdateHook, set by tests, replaces PerformSelfUpdate. It puts the new
// version at binary.DnstmPath.
var SelfUpdateHook func(version string) error
