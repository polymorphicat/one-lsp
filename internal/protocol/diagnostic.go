package protocol

// Diagnostics are document-local. Never retain parser nodes or a type checker
// through a diagnostic, or attach editor versions to shared file records.
type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
	Code     string `json:"code"`
	Source   string `json:"source"`
	Message  string `json:"message"`
}

type Check struct {
	BorrowCheck string `json:"borrowCheck,omitempty"`
	Engine      string `json:"engine,omitempty"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	GoVersion   string `json:"goVersion,omitempty"`
}
