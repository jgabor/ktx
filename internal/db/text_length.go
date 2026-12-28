package db

import (
	"database/sql/driver"
	"fmt"

	"modernc.org/sqlite"
)

// ktx_text_length counts the characters of stored text. It equals SQLite LENGTH
// except that LENGTH stops at the first NUL character, which recorded output can
// contain. Use it wherever stored text is measured in characters; octet_length
// and LENGTH of a BLOB already count every byte.
func init() {
	if err := sqlite.RegisterFunction("ktx_text_length", &sqlite.FunctionImpl{
		NArgs:         1,
		Deterministic: true,
		// Without this the driver copies text only up to the first NUL.
		VolatileArgs: true,
		Scalar: func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			switch value := args[0].(type) {
			case nil:
				return nil, nil
			case string:
				return textLength(value), nil
			case []byte:
				return int64(len(value)), nil
			default:
				return nil, fmt.Errorf("ktx_text_length: unexpected %T", value)
			}
		},
	}); err != nil {
		panic(err)
	}
}

// textLength counts characters the way SQLite does, also in invalid UTF-8: a
// byte from 0xC0 on takes the continuation bytes after it, and every other byte
// counts as one character.
func textLength(text string) int64 {
	characters := int64(0)
	for i := 0; i < len(text); characters++ {
		lead := text[i]
		i++
		if lead >= 0xC0 {
			for i < len(text) && text[i]&0xC0 == 0x80 {
				i++
			}
		}
	}
	return characters
}
