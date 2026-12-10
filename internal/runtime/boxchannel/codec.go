package boxchannel

// The declarations below are the compile seam for acceptance tests, without
// codec behavior. P2 uses only protocol and exec operations.

type execArgs struct {
	Argv  []string `json:"argv,omitempty"`
	Stdin []byte   `json:"stdin,omitempty"`
}

type request struct {
	ID   uint64   `json:"id"`
	Op   string   `json:"op"`
	Args execArgs `json:"args"`
}

type response struct {
	ID   uint64 `json:"id"`
	Exit int    `json:"exit"`
	Out  []byte `json:"out,omitempty"`
	Err  []byte `json:"err,omitempty"`
}

type hello struct {
	Session      string `json:"session"`
	LaunchID     string `json:"launch_id"`
	PodName      string `json:"pod_name"`
	PodUID       string `json:"pod_uid"`
	BootID       string `json:"boot_id"`
	BoxVersion   string `json:"box_version"`
	BundleDigest string `json:"bundle_digest"`
	NonceB       []byte `json:"nonce_b"`
}

type hubProof struct {
	NonceH []byte `json:"nonce_h"`
	ProofH []byte `json:"proof_h"`
}

type boxProof struct {
	ProofB []byte `json:"proof_b"`
}

type cancelFrame struct {
	ID uint64 `json:"id"`
}

type failureCode string

const (
	failureOutputTooLarge failureCode = "output_too_large"
	failureStart          failureCode = "start_failed"
	failureTimeout        failureCode = "timeout"
	failureOverloaded     failureCode = "overloaded"
	failureUnavailable    failureCode = "unavailable"
	failureSlowConsumer   failureCode = "slow_consumer"
	failureInternal       failureCode = "internal_error"
)

type failureFrame struct {
	ID      uint64      `json:"id"`
	Code    failureCode `json:"error"`
	Message string      `json:"message,omitempty"`
}

// controlFrame is a typed sum. Its codec selects the flat wire shape; the Go
// field names here are not a nested JSON envelope.
type controlFrame struct {
	Request  *request
	Response *response
	Hello    *hello
	HubProof *hubProof
	BoxProof *boxProof
	Cancel   *cancelFrame
	Failure  *failureFrame
}

func encodeControl(_ controlFrame) ([]byte, error)   { return nil, nil }
func decodeControl(_ []byte) (controlFrame, error)   { return controlFrame{}, nil }
func encodeChunk(_ uint32, _ []byte) ([]byte, error) { return nil, nil }
func decodeChunk(_ []byte) (uint32, []byte, error)   { return 0, nil, nil }
