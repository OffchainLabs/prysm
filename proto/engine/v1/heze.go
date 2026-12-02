package enginev1

func (ebh *ExecutionBundleHeze) GetDecodedExecutionRequests(limits ExecutionRequestLimits) (*ExecutionRequestsGloas, error) {
	return decodeExecutionRequestListGloas(ebh.ExecutionRequests, limits)
}
