' Asztali parancsikon készítése a konzol nélküli indítóhoz.
Option Explicit
Dim shell, fso, folder, desktop, shortcut
Set shell = CreateObject("WScript.Shell")
Set fso = CreateObject("Scripting.FileSystemObject")
folder = fso.GetParentFolderName(WScript.ScriptFullName)
desktop = shell.SpecialFolders("Desktop")
Set shortcut = shell.CreateShortcut(desktop & "\Stream Deck OBS.lnk")
shortcut.TargetPath = folder & "\StreamDeck.vbs"
shortcut.WorkingDirectory = folder
shortcut.Description = "Stream Deck OBS"
If fso.FileExists(folder & "\assets\stream-deck.ico") Then
    shortcut.IconLocation = folder & "\assets\stream-deck.ico"
End If
shortcut.Save
MsgBox "Kész: az asztalon létrejött a Stream Deck OBS parancsikon.", vbInformation, "Stream Deck OBS"
