package devices

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAnUnsetAutofillServiceMeansPasswordAutoFillIsOff(t *testing.T) {
	assert.True(t, isNoAutofillService("null"))
	assert.True(t, isNoAutofillService(""))
}

func TestAnAutofillServiceComponentMeansPasswordAutoFillIsOn(t *testing.T) {
	assert.False(t, isNoAutofillService("com.google.android.gms/com.google.android.gms.autofill.service.AutofillService"))
}
