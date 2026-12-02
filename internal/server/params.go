package server

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/oapi-codegen/runtime"
)

// bindFailed answers a query parameter the generated binder could not read:
// RequiredParamError when it was missing, InvalidParamFormatError otherwise.
// ci/openapi-gen.sh rewrites the block oapi-codegen emits for this into a call
// of it, so an operation with several filters stays under the CRAP ceiling.
func (siw *ServerInterfaceWrapper) bindFailed(w http.ResponseWriter, r *http.Request, name string, err error) {
	var requiredError *runtime.RequiredParameterError
	if errors.As(err, &requiredError) {
		siw.ErrorHandlerFunc(w, r, &RequiredParamError{ParamName: name})
		return
	}
	siw.ErrorHandlerFunc(w, r, &InvalidParamFormatError{ParamName: name, Err: err})
}

// queryBinder binds the query parameters of one request. check records and answers the first
// parameter that cannot be bound and ignores the ones after it, so an operation with many
// parameters has one branch for them all (ci/openapi-gen.sh rewrites the generated code to it).
type queryBinder struct {
	siw    *ServerInterfaceWrapper
	w      http.ResponseWriter
	r      *http.Request
	failed bool
}

func (siw *ServerInterfaceWrapper) queryBinder(w http.ResponseWriter, r *http.Request) *queryBinder {
	return &queryBinder{siw: siw, w: w, r: r}
}

// check answers err for the parameter name unless an earlier parameter has already failed. A parameter the
// generated binder read is still refused when it is an exact flag whose text is not `true` or `false`.
func (b *queryBinder) check(name string, err error) {
	if err == nil {
		err = exactFlag(b.r, name)
	}
	if err == nil || b.failed {
		return
	}
	b.failed = true
	b.siw.bindFailed(b.w, b.r, name, err)
}

// exactFlags are the boolean query parameters that take only the lower-case text `true` or `false`. The generated
// binder reads a boolean with strconv.ParseBool, which also takes 1, 0, t, f, TRUE and True; SPEC 6.4 makes every
// other text of `ready` a 400.
var exactFlags = map[string]bool{"ready": true}

// exactFlag is the error for the parameter name of r when it is an exact flag sent with a text other than `true` or
// `false`, nil otherwise (left out included).
func exactFlag(r *http.Request, name string) error {
	if !exactFlags[name] {
		return nil
	}
	for _, v := range r.URL.Query()[name] {
		if v != "true" && v != "false" {
			return fmt.Errorf("%s is %q; send true or false", name, v)
		}
	}
	return nil
}
