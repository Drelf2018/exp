package model

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"reflect"

	"gorm.io/gorm/schema"
)

// Serializer 在数据库读写时用来序列化和反序列化。
type Serializer[T any, V driver.Value] struct {
	Scanner func(V) (T, error)
	Valuer  func(T) (V, error)
}

// Scan implements serializer interface.
func (s Serializer[T, V]) Scan(ctx context.Context, field *schema.Field, dst reflect.Value, dbValue any) error {
	if dbValue == nil {
		return nil
	}
	if v, ok := dbValue.(V); ok {
		i, err := s.Scanner(v)
		if err != nil {
			return err
		}
		return field.Set(ctx, dst, i)
	}
	return fmt.Errorf("model: invalid value type: %T", dbValue)
}

// Value implements serializer interface.
func (s Serializer[T, V]) Value(ctx context.Context, field *schema.Field, dst reflect.Value, fieldValue any) (any, error) {
	if fieldValue == nil {
		return nil, nil
	}
	if t, ok := fieldValue.(T); ok {
		return s.Valuer(t)
	}
	return nil, fmt.Errorf("model: invalid field type: %T", fieldValue)
}

func wrap[T any, V driver.Value](fn func(T) V) func(T) (V, error) {
	return func(t T) (V, error) { return fn(t), nil }
}

// ErrorSerializer 用来序列化和反序列化错误接口。
//
//	schema.RegisterSerializer("error", model.ErrorSerializer)
var ErrorSerializer schema.SerializerInterface = Serializer[error, string]{
	Scanner: wrap(errors.New),
	Valuer:  wrap(error.Error),
}

// URLSerializer 用来序列化和反序列化 *url.URL。
//
//	schema.RegisterSerializer("url", model.URLSerializer)
var URLSerializer schema.SerializerInterface = Serializer[*url.URL, string]{
	Scanner: url.Parse,
	Valuer:  wrap((*url.URL).String),
}
