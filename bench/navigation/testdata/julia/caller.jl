include("lib/ink.jl")

function blend(brush)
    first = Ink.draw(brush)
    return first + Ink.draw(brush + 1)
end

preview(brush) = let brush = brush + 1
    blend(brush)
end

println(preview(2))
