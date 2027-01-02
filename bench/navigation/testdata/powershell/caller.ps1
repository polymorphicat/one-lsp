. "$PSScriptRoot/lib/ink.ps1"

$Shade = 'coral'
function Show-Palette([string]$Shade) {
    $sample = Format-Ink $shade
    "$sample / $Shade"
}

Show-Palette $Shade
format-ink '$Shade'
