defmodule Palette.Pen do
  def draw(level), do: adjust(level)
  def draw(level, offset), do: adjust(level) + offset

  defp adjust(level), do: level * 2
end
