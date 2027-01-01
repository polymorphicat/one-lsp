local Pen = require('lib.pen')
local Blue = setmetatable({}, {__index = Pen})
Blue.__index = Blue

function Blue:draw(n)
    return n + 2
end

return Blue
