// Hermetic certification for the csharp-dapper-stub bridge.
//
// The stub is a proof-of-replace placeholder: it intentionally ships no
// repositories/DbContext, so the composed project does not compile — that
// is the documented stub contract (see ../README.md). What CAN be
// certified is the composition shape: generating csharp-rest with
// --replace persistence=<stub> renders transport+domain+core with the
// stub's marker file and WITHOUT any EF Core persistence artifacts.
// If someone swaps real Dapper templates in, this suite should grow
// build assertions instead of being deleted.
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

const generated = join(import.meta.dirname, "generated");
let checks = 0;
let failed = 0;

function check(name, ok, detail = "") {
  checks++;
  if (ok) {
    console.log(`✅ ${name}${detail ? ` (${detail})` : ""}`);
  } else {
    failed++;
    console.log(`❌ ${name}${detail ? ` (${detail})` : ""}`);
  }
}

check("generated project exists", existsSync(generated), generated);

const marker = join(generated, "README_DAPPER.md");
check("stub marker README_DAPPER.md rendered", existsSync(marker));
if (existsSync(marker)) {
  const content = readFileSync(marker, "utf8");
  check("marker names the Dapper stub", content.includes("Dapper stub"), content.split("\n")[0]);
}

check(
  "EF Core persistence project absent (replaced)",
  !existsSync(join(generated, "src", "Infrastructure")),
  "src/Infrastructure must not exist in a dapper-stub composition",
);

const controllersDir = join(generated, "src", "WebApi", "Controllers");
const controllers = existsSync(controllersDir)
  ? readdirSync(controllersDir).filter((f) => f.endsWith("Controller.g.cs"))
  : [];
check("transport controllers rendered", controllers.length > 0, `${controllers.length} controller(s)`);

check("domain layer rendered", existsSync(join(generated, "src", "Domain")));
check("application layer rendered", existsSync(join(generated, "src", "Application")));
check(
  "solution file rendered",
  existsSync(generated) && readdirSync(generated).some((f) => f.endsWith(".sln")),
);

console.log(`\n============================================================`);
console.log(`Checks: ${checks}  Failed: ${failed}`);
if (failed > 0) {
  console.log(`✗ NOT CERTIFIED — csharp-dapper-stub composition shape is wrong`);
  process.exit(1);
}
console.log(`✓ CERTIFIED — csharp-dapper-stub composes (replace works, EF Core absent)`);
