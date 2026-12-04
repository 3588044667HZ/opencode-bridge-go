param(
  [Parameter(Mandatory = $true)][string]$OutFile,
  [int]$MaxWidth = 1600,
  [int]$Quality = 80
)

$ErrorActionPreference = "Stop"

try {
  Add-Type -AssemblyName System.Windows.Forms
  Add-Type -AssemblyName System.Drawing

  if (-not [Environment]::UserInteractive) {
    throw "No interactive desktop session is available."
  }

  $bounds = [System.Windows.Forms.SystemInformation]::VirtualScreen
  if ($bounds.Width -le 0 -or $bounds.Height -le 0) {
    throw "No desktop display is available."
  }

  $source = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
  $graphics = [System.Drawing.Graphics]::FromImage($source)
  try {
    $graphics.CopyFromScreen($bounds.Left, $bounds.Top, 0, 0, $source.Size)
  } finally {
    $graphics.Dispose()
  }

  $bitmap = $source
  $resized = $false
  $width = $source.Width
  $height = $source.Height

  if ($MaxWidth -gt 0 -and $source.Width -gt $MaxWidth) {
    $ratio = $MaxWidth / $source.Width
    $width = [int][Math]::Round($source.Width * $ratio)
    $height = [int][Math]::Round($source.Height * $ratio)
    $scaled = New-Object System.Drawing.Bitmap $width, $height
    $scaleGraphics = [System.Drawing.Graphics]::FromImage($scaled)
    try {
      $scaleGraphics.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
      $scaleGraphics.DrawImage($source, 0, 0, $width, $height)
    } finally {
      $scaleGraphics.Dispose()
    }
    $bitmap = $scaled
    $resized = $true
  }

  $directory = Split-Path -Parent $OutFile
  if ($directory -and -not (Test-Path -LiteralPath $directory)) {
    New-Item -ItemType Directory -Force -Path $directory | Out-Null
  }

  $codec = [System.Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() |
    Where-Object { $_.MimeType -eq "image/jpeg" } |
    Select-Object -First 1
  if (-not $codec) {
    throw "No JPEG encoder is available."
  }
  $parameters = New-Object System.Drawing.Imaging.EncoderParameters 1
  $parameters.Param[0] = New-Object System.Drawing.Imaging.EncoderParameter(
    [System.Drawing.Imaging.Encoder]::Quality,
    [long]$Quality
  )
  $bitmap.Save($OutFile, $codec, $parameters)

  $bitmap.Dispose()
  if ($resized) {
    $source.Dispose()
  }

  $sessionId = [System.Diagnostics.Process]::GetCurrentProcess().SessionId
  [ordered]@{
    width = $width
    height = $height
    sessionId = $sessionId
    interactive = [Environment]::UserInteractive
    virtualScreen = [ordered]@{
      left = $bounds.Left
      top = $bounds.Top
      width = $bounds.Width
      height = $bounds.Height
    }
  } | ConvertTo-Json -Compress
} catch {
  [Console]::Error.WriteLine($_.Exception.Message)
  exit 1
}
