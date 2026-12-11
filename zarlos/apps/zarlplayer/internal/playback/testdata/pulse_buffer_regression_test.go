package playback_test

// Pulse regressions now exercise the resolved dependency through its public API
// in ../pulse_*_test.go. scripts/test_pulse_regression.py runs those tests against
// a private synthetic protocol server; it does not inject package-private code.
