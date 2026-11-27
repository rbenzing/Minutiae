package postbox

// BodyOf is the body an Object view references: nil for a sealed object (ruling B11) and for
// the zero Object.
func BodyOf(o Object) []byte {
	if o.v == nil {
		return nil
	}
	return o.v.buf[o.body : int(o.body)+o.Len]
}

// StepsOf is the step count of a value's check.
func StepsOf(v *Value) int { return v.steps }

// ElemStepsOf is the count of element skips Elem's seeks have taken on a value.
func ElemStepsOf(v *Value) int { return v.seekSteps }
