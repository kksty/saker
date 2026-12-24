package main

import "testing"

func TestConsoleListenerRejectsASecondInstance(t *testing.T) {
	first, err := listenConsole("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := listenConsole(first.Addr().String())
	if err == nil {
		_ = second.Close()
		t.Fatalf("a second instance could bind the console address %s", first.Addr())
	}
}
