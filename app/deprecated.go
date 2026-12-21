package app

import (
	"fmt"
	"html/template"
	"reflect"
	"sync"

	"openholm.com/core/theme"
)

// regDeprecated remembers a DeprecatedFunc registration for the check that runs once every module registered.
type regDeprecated struct {
	module, old, replacement, since string
}

// DeprecatedFunc implements module.Registrar. The alias is theme-bound only to reach the theme's Handle
// for the once-per-theme warning; the replacement is found when the alias first runs, so it may be
// registered later (by any module, plain or theme-bound).
func (r *registrar) DeprecatedFunc(old, replacement, since string) {
	if old == "" || replacement == "" || old == replacement || since == "" {
		r.errs = append(r.errs, fmt.Errorf("DeprecatedFunc(%q, %q, %q): need two different names and a version", old, replacement, since))
		return
	}
	if _, dup := r.funcs[old]; dup || r.bound.names[old] {
		r.errs = append(r.errs, fmt.Errorf("template func %q already registered", old))
		return
	}
	r.bound.names[old] = true
	r.app.funcBy[old] = r.name
	r.app.deprecated = append(r.app.deprecated, regDeprecated{module: r.name, old: old, replacement: replacement, since: since})
	funcs, bound := r.funcs, r.bound
	r.bound.builders = append(r.bound.builders, func(h theme.Handle) template.FuncMap {
		var (
			once sync.Once
			fn   reflect.Value
		)
		return template.FuncMap{old: func(args ...any) (any, error) {
			theme.Deprecated(h, old, replacement, since)
			once.Do(func() { fn = findFunc(funcs, bound, replacement, h) })
			if !fn.IsValid() {
				return nil, fmt.Errorf("deprecated func %q: replacement %q is not available", old, replacement)
			}
			return callFunc(old, fn, args)
		}}
	})
}

// findFunc looks name up among the plain funcs, then the theme-bound ones built for h.
func findFunc(funcs template.FuncMap, bound *boundFuncs, name string, h theme.Handle) reflect.Value {
	if f, ok := funcs[name]; ok {
		return reflect.ValueOf(f)
	}
	for _, build := range bound.builders {
		if f, ok := build(h)[name]; ok {
			return reflect.ValueOf(f)
		}
	}
	return reflect.Value{}
}

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// callFunc calls a template func the way text/template does: args are converted to the parameter types
// (numbers between kinds, nil to the zero value) and a second result is the error.
func callFunc(name string, fn reflect.Value, args []any) (any, error) {
	ft := fn.Type()
	if ft.Kind() != reflect.Func {
		return nil, fmt.Errorf("deprecated func %q: replacement is not a func", name)
	}
	n := ft.NumIn()
	if len(args) < n-btoi(ft.IsVariadic()) || (!ft.IsVariadic() && len(args) > n) {
		return nil, fmt.Errorf("deprecated func %q: wrong number of arguments: got %d", name, len(args))
	}
	in := make([]reflect.Value, len(args))
	for i, a := range args {
		pt := paramType(ft, i)
		v := reflect.ValueOf(a)
		switch {
		case !v.IsValid():
			v = reflect.Zero(pt)
		case v.Type().AssignableTo(pt):
		case numeric(v.Kind()) && numeric(pt.Kind()):
			v = v.Convert(pt)
		default:
			return nil, fmt.Errorf("deprecated func %q: argument %d is %s, want %s", name, i+1, v.Type(), pt)
		}
		in[i] = v
	}
	out := fn.Call(in)
	switch {
	case len(out) == 2 && out[1].Type().Implements(errorType):
		if err, _ := out[1].Interface().(error); err != nil {
			return nil, err
		}
		return out[0].Interface(), nil
	case len(out) == 1:
		return out[0].Interface(), nil
	}
	return nil, fmt.Errorf("deprecated func %q: replacement must return a value and an optional error", name)
}

func paramType(ft reflect.Type, i int) reflect.Type {
	if ft.IsVariadic() && i >= ft.NumIn()-1 {
		return ft.In(ft.NumIn() - 1).Elem()
	}
	return ft.In(i)
}

func numeric(k reflect.Kind) bool {
	return k >= reflect.Int && k <= reflect.Float64
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
