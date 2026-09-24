import { mkdir, writeFile } from "node:fs/promises";
import wabtInit from "wabt";

const output = JSON.stringify({
  kind: "http",
  method: "POST",
  url: "https://example.invalid/wasm-fixture",
  body: '{"fixture":true}',
});
const escaped = output.replaceAll("\\", "\\\\").replaceAll('"', '\\"');
const wat = `(module
  (memory (export "memory") 1)
  (data (i32.const 0) "${escaped}")
  (func (export "vibedeck_alloc") (param i32) (result i32)
    i32.const 1024)
  (func (export "vibedeck_handle") (param i32 i32) (result i64)
    i64.const ${Buffer.byteLength(output)})
)
`;

const wabt = await wabtInit();
const module = wabt.parseWat("fixture.wat", wat);
const { buffer } = module.toBinary({ log: false, write_debug_names: true });
await mkdir(new URL("../testdata/wasm/", import.meta.url), { recursive: true });
await writeFile(new URL("../testdata/wasm/fixture.wat", import.meta.url), wat);
await writeFile(new URL("../testdata/wasm/fixture.wasm", import.meta.url), Buffer.from(buffer));
