package domain

// Labels capiflow puts on everything it creates in a Docker, so it can tell its
// own resources apart from the rest of the host.
const (
	LabelManaged   = "io.capiflow.managed"
	LabelWorkspace = "io.capiflow.workspace"
	LabelWorkflow  = "io.capiflow.workflow"
)
