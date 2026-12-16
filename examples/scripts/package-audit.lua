-- package-audit.lua
-- Audit a package: list its classes and report their code structure
--
-- Usage: vsp -s dev lua examples/scripts/package-audit.lua

local PKG = "$ZADT_VSP"

print("=== Package Audit: " .. PKG .. " ===")
print()

-- 1. Find all classes in the package
local classes = searchObject(PKG .. "*", "CLAS")
print("Classes found: " .. #classes)
for _, c in ipairs(classes) do
    print("  " .. c.name)
end
print()

-- 2. Parse statistics
print("=== Code Structure ===")
for _, cls in ipairs(classes) do
    local source = getSource("CLAS", cls.name)
    if source then
        local stmts = parse(source)
        local types = {}
        for _, s in ipairs(stmts) do
            types[s.type] = (types[s.type] or 0) + 1
        end
        print(cls.name .. ": " .. #stmts .. " statements")
        if types["MethodImplementation"] then
            print("  methods: " .. types["MethodImplementation"])
        end
        if types["Data"] then
            print("  data declarations: " .. types["Data"])
        end
    end
end

-- 3. System info
print()
print("=== System ===")
local info = systemInfo()
if info then
    print("System: " .. info.systemId .. " (" .. info.sapRelease .. ")")
end
