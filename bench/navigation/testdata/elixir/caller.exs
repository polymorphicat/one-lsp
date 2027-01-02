Code.require_file("lib/pen.ex", __DIR__)

defmodule Canvas do
  alias Palette.Pen, as: Brush

  def blend(level) do
    first = Brush.draw(level)
    second = level |> Brush.draw(2)
    Enum.map([first, second], fn level -> Brush.draw(level) end)
  end

  def dynamic(brush, input), do: brush.draw(input)
end

IO.inspect(Canvas.blend(3))
IO.inspect(Palette.Pen.draw(4))
