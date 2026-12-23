const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const test = require("node:test");

const read = name => fs.readFileSync("src/web/" + name, "utf8");
function load(cookie) {
  const button = {};
  const document = {
    cookie, documentElement:{}, getElementById:()=>button, querySelectorAll:()=>[],
    createTreeWalker:()=>({nextNode:()=>false})
  };
  const location = {protocol:"https:",reload(){ this.reloaded = true; }};
  const context = {document,location,NodeFilter:{SHOW_TEXT:4}};
  vm.runInNewContext(read("i18n.js"), context);
  return {...context,button};
}

test("language preference is explicit, persistent and independent of the session", () => {
  for (const cookie of ["","rmq_lang=invalid","other_rmq_lang=zh-CN"]) {
    const {document,button,location} = load(cookie);
    assert.equal(document.documentElement.lang,"en");
    button.onclick();
    assert.match(document.cookie,/^rmq_lang=zh-CN; Path=\/; Max-Age=31536000; SameSite=Lax; Secure$/);
    assert.ok(location.reloaded);
  }
  const zh = load("other=abc; rmq_lang=zh-CN");
  assert.equal(zh.document.documentElement.lang,"zh-CN");
  assert.equal(zh.tr("消费组"),"消费组");
  zh.button.onclick();
  assert.match(zh.document.cookie,/^rmq_lang=en;/);
});

test("all translated literals and console template labels have English text", () => {
  const {tr,uiError} = load("");
  for (const file of ["app.js","login.js","progress.js","reset.js","overview.js"]) {
    for (const [,literal] of read(file).matchAll(/\btr\(("(?:\\.|[^"\\])*")\)/g)) {
      assert.doesNotMatch(tr(JSON.parse(literal)),/\p{Script=Han}/u,file+" "+literal);
    }
  }
  for (const [,key] of read("index.html").matchAll(/(?:>|aria-label="|title=")([^<>"\n]*[\u4e00-\u9fff][^<>"\n]*)[<"]/g)) {
    if (key !== "简体中文") assert.doesNotMatch(tr(key),/\p{Script=Han}/u,key);
  }
  assert.equal(uiError("RocketMQ 返回错误码 26"),"RocketMQ error code 26");
  assert.match(uiError("Broker 拒绝访问，请核对 ACL 权限"),/denied/);
  assert.equal(tr("constructor"),"constructor");
  assert.equal(uiError("Unknown broker failure"),"Unknown broker failure");
});
