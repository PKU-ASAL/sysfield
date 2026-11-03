package main

import (
	"fmt"
	"net/http"
	"strconv"
)

func observationConfig(value string) (http.Handler, error) {
	expected, e := strconv.ParseBool(value)
	if e != nil {
		return nil, fmt.Errorf("invalid observation expectation")
	}
	n := 0
	if expected {
		n = 1
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "# TYPE cyberfield_observation_expected gauge\ncyberfield_observation_expected %d\n", n)
	}), nil
}
