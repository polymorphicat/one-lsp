source(file = "R/scale.R")

compare <- function(value) {
  first <- adjust(value)
  first + adjust(value + offset)
}

apply_one <- function(adjust, value) adjust(value)
format_row <- function(value) list(adjust = value)
