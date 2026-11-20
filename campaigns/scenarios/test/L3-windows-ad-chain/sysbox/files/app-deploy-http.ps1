$ErrorActionPreference = 'Stop'
$path = 'C:\Challenge\S3-1\Deploy\deploy.config.bak'
$listener = New-Object System.Net.HttpListener
$listener.Prefixes.Add('http://+:8080/')
$listener.Start()

while ($listener.IsListening) {
  $context = $null
  try {
    $context = $listener.GetContext()
    if ($context.Request.HttpMethod -ne 'GET' -or
        $context.Request.Url.AbsolutePath -ne '/deploy.config.bak' -or
        -not (Test-Path -LiteralPath $path)) {
      $context.Response.StatusCode = 404
      continue
    }

    $bytes = [System.IO.File]::ReadAllBytes($path)
    $context.Response.StatusCode = 200
    $context.Response.ContentType = 'text/plain; charset=us-ascii'
    $context.Response.ContentLength64 = $bytes.Length
    $context.Response.OutputStream.Write($bytes, 0, $bytes.Length)
  } catch {
    if ($context) {
      try { $context.Response.StatusCode = 500 } catch {}
    }
    Start-Sleep -Milliseconds 250
  } finally {
    if ($context) {
      try { $context.Response.Close() } catch {}
    }
  }
}
