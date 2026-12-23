package engine

import (
	"context"
	"slices"

	"github.com/zarldev/zarlmono/zkit/agent/inference"
)

const maxInspectionInferenceMetadata = 32

func (l *LiveRunner) recordInferenceMetadata(o AuxiliaryObservation) {
	snapshot := o.Inference.MetadataSnapshot()
	l.inferenceMu.Lock()
	defer l.inferenceMu.Unlock()
	for i := range l.inferenceMetadata {
		current := l.inferenceMetadata[i]
		if current.Operation == snapshot.Operation && current.Member == snapshot.Member && current.TaskID == snapshot.TaskID {
			l.inferenceMetadata[i] = snapshot
			return
		}
	}
	l.inferenceMetadata = append(l.inferenceMetadata, snapshot)
	if len(l.inferenceMetadata) > maxInspectionInferenceMetadata {
		l.inferenceMetadata = l.inferenceMetadata[len(l.inferenceMetadata)-maxInspectionInferenceMetadata:]
	}
}

func (l *LiveRunner) inspectionInferenceMetadata() []inference.InferenceMetadataSnapshot {
	l.inferenceMu.Lock()
	defer l.inferenceMu.Unlock()
	return slices.Clone(l.inferenceMetadata)
}

func (l *LiveRunner) forwardAuxiliaryObservation(ctx context.Context, o AuxiliaryObservation) {
	l.recordInferenceMetadata(o)
	l.auxiliaryObserved(ctx, o)
}
