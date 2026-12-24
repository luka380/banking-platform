package handler

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin/binding"
)

const longestText = 255

// shortText matches the JSON fields that a page shows in one line.
var shortText = regexp.MustCompile(`(^|_)(name|username|title|address|phone|email|gender|position|department|purpose|number|code|status|jmbg)$`)

// textLimits refuses names, addresses and similar texts that no page can show. It checks
// every request with a JSON body, after the rules in the binding tags.
type textLimits struct{ binding.StructValidator }

func init() { binding.Validator = textLimits{binding.Validator} }

func (l textLimits) ValidateStruct(body any) error {
	if err := l.StructValidator.ValidateStruct(body); err != nil {
		return err
	}
	return errors.Join(tooLong(reflect.ValueOf(body))...)
}

func tooLong(v reflect.Value) (problems []error) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Slice:
		for i := range v.Len() {
			problems = append(problems, tooLong(v.Index(i))...)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			field, kind := v.Field(i), v.Type().Field(i)
			if !kind.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(kind.Tag.Get("json"), ",")
			if field.Kind() == reflect.Pointer {
				field = field.Elem()
			}
			if field.Kind() != reflect.String {
				problems = append(problems, tooLong(field)...)
			} else if shortText.MatchString(name) && utf8.RuneCountInString(field.String()) > longestText {
				problems = append(problems, fmt.Errorf("%s must have at most %d characters", name, longestText))
			}
		}
	}
	return problems
}
