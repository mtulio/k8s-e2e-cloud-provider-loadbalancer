package lbtest

// ConfigAttribute is a key-value pair describing one piece of load-balancer or
// backend-pool configuration, as read back from the provider's API. The report
// prints these verbatim so a reader can tell exactly what was under test.
//
// Provider-neutral on purpose: the keys are whatever the provider calls them,
// but the report path never sees a cloud SDK type.
type ConfigAttribute struct {
	Key   string
	Value string
}
