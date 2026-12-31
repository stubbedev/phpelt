package protocol

// CoverageExperimental is the member of ClientCapabilities.Experimental by which a client asks for CoverageNotification.
type CoverageExperimental struct {
	Coverage bool `json:"phpeltCoverage,omitzero"`
}

// CoverageNotification is not of the protocol. It has what the tests ran of an open document, which a client may show in
// the margin.
var CoverageNotification = Notification[CoverageParams]{message{"phpelt/coverage", ToClient, false}}

// CoverageParams is all that is known of a version of a document, in place of what was sent before.
type CoverageParams struct {
	URI     DocumentURI     `json:"uri"`
	Version int32           `json:"version"`
	Lines   []CoverageLines `json:"lines"`
}

// CoverageLines are lines that follow each other with the same state, counted from 0 with the last among them.
type CoverageLines struct {
	First uint32 `json:"first"`
	Last  uint32 `json:"last"`
	// State is ran, partly, unrun or impossible.
	State string `json:"state"`
}
