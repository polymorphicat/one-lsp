local Pen = require('lib.pen')
local Red = setmetatable({}, {__index = Pen})
Red.__index = Red

function Red:draw(n)
    return n + 1
end

return Red
