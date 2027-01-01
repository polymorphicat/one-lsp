#!/usr/bin/env bash
source ./ink.sh

brush=red
x=$(tone "$brush")
printf '%s\n' "$x"
tone "$brush"
