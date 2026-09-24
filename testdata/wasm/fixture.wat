(module
  (memory (export "memory") 1)
  (data (i32.const 0) "{\"kind\":\"http\",\"method\":\"POST\",\"url\":\"https://example.invalid/wasm-fixture\",\"body\":\"{\\\"fixture\\\":true}\"}")
  (func (export "vibedeck_alloc") (param i32) (result i32)
    i32.const 1024)
  (func (export "vibedeck_handle") (param i32 i32) (result i64)
    i64.const 104)
)
