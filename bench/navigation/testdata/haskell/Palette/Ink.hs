module Palette.Ink (draw, prime) where

draw :: Int -> Int
draw 0 = 0
draw count = prime count + shade
  where shade = 1

prime :: Int -> Int
prime count = 2 * count
