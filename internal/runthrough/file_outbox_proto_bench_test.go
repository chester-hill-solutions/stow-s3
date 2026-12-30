package runthrough

import (
	"encoding/json"
)

func benchmarkEncodeOutboxJSON(state outboxState) ([]byte, error) {
	return json.MarshalIndent(persistedOutbox{Provenance: state.provenance, Version: 3, Entries: state.entries, Prepared: state.prepared, Seq: state.seq, NextToken: state.nextToken}, "", "  ")
}
