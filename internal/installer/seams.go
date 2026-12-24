package installer

import "github.com/net2share/dnstm/internal/seams"

func init() {
	for i := range transportBinaries {
		seams.Paths(&transportBinaries[i])
	}
}
