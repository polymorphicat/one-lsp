"""Haskell binding boundaries for the marker-based navigation runner."""
from .cases import decl, definition, fixture, implementation, refs, typed


HASKELL = fixture(["haskell"], {
    "src/Paint/Ink.hs": """module Paint.Ink («export»draw, erase) where

«sig»draw :: Int -> Int
«first»draw 0 = 0
«second»draw n = «recur»draw (n - 1) + 2
erase x = x
secret x = x
""",
    "Other.hs": """module Other where
draw x = 1
unknown x = 0
""",
    "Main.hs": """module Main where
import qualified Paint.Ink as Ink hiding (erase)
import Paint.Ink («item»draw)
import Other (draw)

proof «arg»x =
  let «local»y = Ink.«call»draw «use»x
      f «inner»x = «nested»x + «captured»y
  in f «use2»x
ambiguous = «conflict»draw 0
missing = «missing»unknown 1
rejected = Ink.«private»secret 0 + Ink.«hidden»erase 0
""",
}, [
    definition("call", "first", label="qualified import"),
    decl("call", "sig"),
    implementation("call", "first", "second", label="function equations"),
    definition("item", "first", label="named import"),
    refs("first", "export", "sig", "second", "recur", "item", "call"),
    definition("nested", "inner", label="shadowing parameter"),
    definition("captured", "local", label="recursive let scope"),
    refs("arg", "use", "use2"),
    typed("use"),
    definition("conflict", label="two explicit imports"),
    definition("missing", label="outside import list"),
    definition("private", label="outside export list"),
    definition("hidden", label="qualified hiding list"),
])
