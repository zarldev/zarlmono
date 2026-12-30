package tools

//go:generate go tool goenums -f program_failure_stage_enum.go

// programFailureStage locates a program failure independently of its error kind.
type programFailureStage int

const (
	noDiagnosis            programFailureStage = iota // invalid unknown
	parse                                             // parse
	callValidation                                    // call_validation
	dispatch                                          // dispatch
	nestedResultConversion                            // nested_result_conversion
	scriptEvaluation                                  // script_evaluation
	emit                                              // emit
)
