module Main where

import Palette.Ink (prime)
import qualified Palette.Ink as Ink

proof brush =
  let sample = Ink.draw brush
      adjust brush = prime brush
  in sample + adjust brush

main :: IO ()
main = print (proof 3 + Ink.draw 1)
