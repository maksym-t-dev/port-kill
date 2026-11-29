# VHS tape script to record a smooth PortKill demo GIF.
# Usage: vhs demo/portkill.tape

Output demo/portkill.gif

Set Shell "pwsh"
Set FontSize 15
Set Width 1200
Set Height 720
Set Theme "TokyoNight"
Set Padding 16
Set TypingSpeed 45ms

# Start a temporary local listener on :3000 in the background so the kill demo has a live target.
Hide
Type "$demoProc = Start-Process -PassThru -WindowStyle Hidden -FilePath python -ArgumentList '-m','http.server','3000'"
Enter
Sleep 1.2s
Type "Clear-Host"
Enter
Show

Type "portkill"
Enter
Sleep 1.8s

Type "/"
Sleep 300ms
Type "3000"
Sleep 900ms
Enter
Sleep 1s

Type "t"
Sleep 800ms
Type "t"
Sleep 800ms
Type "t"
Sleep 800ms

Type "s"
Sleep 800ms

Type "x"
Sleep 1.8s

Type "q"
Sleep 500ms

# Ensure cleanup if the process is still running.
Hide
Type "if ($demoProc -and -not $demoProc.HasExited) { Stop-Process -Id $demoProc.Id -Force }"
Enter
Sleep 300ms
Show
