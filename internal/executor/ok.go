package executor

func BoolPtr(v bool) *bool { return &v }

func (e Event) IsOK() bool { return e.OK != nil && *e.OK }

func (e Event) NotOK() bool { return e.OK != nil && !*e.OK }
