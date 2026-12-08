const {readFileSync, writeFileSync} = require("node:fs");
const {resolve} = require("node:path");
const rules = require("../internal/searchref/rules.json");

// 追踪脚本保持单文件；更新规则后用 go generate ./internal/searchref 同步内嵌白名单。
function syncRules(script) {
  const marker = "  // 搜索规则（自动生成）\n";
  const end = "  // 搜索规则结束";
  const start = script.indexOf(marker), stop = script.indexOf(end);
  if (start < 0 || stop < start) throw new Error("追踪脚本缺少搜索规则标记");
  const rows = rules.map(({hosts, paths, keys}) => "    " + JSON.stringify({hosts, paths, keys}));
  return script.slice(0, start + marker.length) + "  var searchRules = [\n" + rows.join(",\n") + "\n  ];\n" + script.slice(stop);
}

module.exports = syncRules;
if (require.main === module) {
  const file = resolve(__dirname, "../web/tracker.js");
  writeFileSync(file, syncRules(readFileSync(file, "utf8")));
}
