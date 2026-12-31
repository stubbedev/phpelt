local server = assert(arg[1], "usage: nvim --clean --headless -l scripts/nvim-smoke.lua <phpelt binary>")
local root = vim.fs.dirname(vim.fs.dirname(vim.fs.abspath(arg[0])))
local timeout_ms = 30000

local function fail(message)
  io.stderr:write("nvim smoke test failed: " .. message .. "\n")
  os.exit(1)
end

local function wait_for(what, probe)
  local value
  if not vim.wait(timeout_ms, function()
    value = probe()
    return value
  end, 50) then
    fail("no " .. what)
  end
  return value
end

local docs = table.concat(vim.fn.readfile(root .. "/docs/editors.md"), "\n")
local documented = docs:match("## Neovim.-```lua\n(.-)```") or fail("docs/editors.md has no configuration for Neovim")
assert(load(documented, "docs/editors.md"))()
vim.lsp.config("phpelt", { cmd = { server, "lsp" } })

local workspace = root .. "/editors/vscode/test/integration/workspace/"

local function open(path)
  vim.cmd.edit(workspace .. path)
  return wait_for("client for " .. path, function()
    return vim.lsp.get_clients({ bufnr = 0, name = "phpelt" })[1]
  end)
end

local function request(client, method, params)
  local response, err = client:request_sync(method, params, timeout_ms, 0)
  if not response or response.err then
    fail(method .. " failed: " .. vim.inspect(response or err))
  end
  return response.result
end

local document = function() return vim.lsp.util.make_text_document_params(0) end

local function hover(client, word, expected)
  local row, column = unpack(vim.fn.searchpos(word, "cnw"))
  local found = request(client, "textDocument/hover", { textDocument = document(), position = { line = row - 1, character = column } })
  if not found or not found.contents.value:find(expected, 1, true) then
    fail("hover on " .. word .. " lacks " .. expected .. ": " .. vim.inspect(found))
  end
end

local client = open("src/Book.php")
local book = vim.api.nvim_get_current_buf()
wait_for("report of the missing method", function()
  return vim.iter(vim.diagnostic.get(book)):any(function(report) return report.message:find("missing", 1, true) end)
end)
local signs = {}
wait_for("signs of the coverage", function()
  signs = vim.api.nvim_buf_get_extmarks(book, vim.api.nvim_create_namespace("phpelt.coverage"), 0, -1, { details = true })
  return #signs > 0
end)
if #signs ~= 2 or signs[1][2] ~= 8 or signs[1][4].sign_hl_group == signs[2][4].sign_hl_group or signs[2][2] ~= 14 then
  fail("the signs of the coverage are other than expected: " .. vim.inspect(signs))
end
hover(client, "price(3", "function price(int $count): int")

local all = { start = { line = 0, character = 0 }, ["end"] = { line = vim.api.nvim_buf_line_count(0), character = 0 } }
if #request(client, "textDocument/inlayHint", { textDocument = document(), range = all }) == 0 then
  fail("no inlay hints, which are on by default")
end

local lens
for _, found in ipairs(request(client, "textDocument/codeLens", { textDocument = document() })) do
  local resolved = request(client, "codeLens/resolve", found)
  if resolved.command.title == "1 reference" then
    lens = resolved.command
  end
end
if not lens then
  fail("no lens with one reference")
end
client:exec_cmd(lens, { bufnr = book })
local items = vim.fn.getqflist()
if #items ~= 1 or items[1].lnum ~= lens.arguments[1].locations[1].range.start.line + 1 then
  fail("the lens does not list its reference: " .. vim.inspect(items))
end
vim.cmd.cclose()

hover(open("resources/views/show.blade.php"), "strtoupper", "function strtoupper")
open("resources/views/show.twig")

print("nvim smoke test passed")
os.exit(0)
