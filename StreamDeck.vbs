' Stream Deck OBS indítása konzol- és PowerShell-ablak nélkül.
Option Explicit
Dim shell, fso, folder, scriptPath, command
Set shell = CreateObject("WScript.Shell")
Set fso = CreateObject("Scripting.FileSystemObject")
folder = fso.GetParentFolderName(WScript.ScriptFullName)
shell.CurrentDirectory = folder

If fso.FileExists(folder & "\StreamDeckOBS.exe") Then
    command = """" & folder & "\StreamDeckOBS.exe"""
Else
    scriptPath = folder & "\stream_deck.py"
    ' A pythonw.exe nem nyit konzolablakot.
    command = "pythonw.exe """ & scriptPath & """"
End If

On Error Resume Next
shell.Run command, 0, False
If Err.Number <> 0 Then
    MsgBox "Nem sikerült elindítani a Stream Decket." & vbCrLf & vbCrLf & _
           "Ellenőrizd, hogy a Python telepítve van, majd futtasd egyszer az Install_Dependencies.bat fájlt." & vbCrLf & _
           "Részletek: logs\stream_deck.log", vbCritical, "Stream Deck OBS"
End If
