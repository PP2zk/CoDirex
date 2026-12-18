const fs = require("node:fs");
module.exports = name => {
    const source = fs.readFileSync(__dirname + "/" + name + ".js","utf8");
    const runtime = fs.readFileSync(__dirname + "/renderer.js","utf8");
    return "async input => (await ("+runtime+")("+source+",input)).value";
};
