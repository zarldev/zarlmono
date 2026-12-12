package llm

//go:generate go tool goenums -f model_information_enum.go

// modelProtocol identifies a public inference protocol, not an adapter's
// endpoint selection or token-limit field. Adapters translate at their boundary;
// this vocabulary does not replace openai.EndpointKind or its configuration.
type modelProtocol int

const (
	protocolUnknown         modelProtocol = iota // unknown
	protocolChatCompletions                      // chat_completions
	protocolResponses                            // responses
	protocolMessages                             // messages
	protocolGenerateContent                      // generate_content
)
