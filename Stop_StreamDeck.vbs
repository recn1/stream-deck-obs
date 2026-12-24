' A futó Stream Deck leállítása ablak nélkül.
Option Explicit
Dim shell, fso, folder
Set shell = CreateObject("WScript.Shell")
Set fso = CreateObject("Scripting.FileSystemObject")
folder = fso.GetParentFolderName(WScript.ScriptFullName)
shell.CurrentDirectory = folder
If fso.FileExists(folder & "\StreamDeckOBS.exe") Then
    shell.Run """" & folder & "\StreamDeckOBS.exe"" --stop", 0, False
Else
    shell.Run "pythonw.exe """ & folder & "\stream_deck.py"" --stop", 0, False
End If
