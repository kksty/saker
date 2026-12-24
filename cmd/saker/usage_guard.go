package main

func guardBareInvocation(args []string, usage func(), exit func(int)) bool {
	if len(args) != 1 {
		return false
	}
	usage()
	exit(2)
	return true
}
