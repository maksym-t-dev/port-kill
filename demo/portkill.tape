# VHS tape script to record a smooth PortKill demo GIF.
# Usage: vhs demo/portkill.tape

Output demo/portkill.gif

Set Shell "pwsh"
Set FontSize 14
Set Width 960
Set Height 560
Set Theme "TokyoNight"
Set Padding 12
Set Framerate 15
Set TypingSpeed 35ms

# Start a temporary local listener on :3000 in the background so the kill demo has a live target.
Hide
Type "$demoProc = Start-Process -PassThru -WindowStyle Hidden -FilePath python -ArgumentList '-m','http.server','3000'"
Enter
Sleep 1s
Type "Clear-Host"
Enter
Show

Type "portkill"
Enter
Sleep 1.2s

Type "/"
Sleep 200ms
Type "3000"
Sleep 500ms
Enter
Sleep 600ms

Type "t"
Sleep 500ms
Type "t"
Sleep 500ms
Type "t"
Sleep 500ms

Type "s"
Sleep 500ms

Type "x"
Sleep 1.2s

Type "q"
Sleep 300ms

# Ensure cleanup if the process is still running.
Hide
Type "if ($demoProc -and -not $demoProc.HasExited) { Stop-Process -Id $demoProc.Id -Force }"
Enter
Sleep 300ms
Show
