# lokyn-app
App to help managing lokyn translation files

## Project file

A project is a folder with a `.lokyn/lokynproj.json` file. The app always works
in the folder you open, whatever `LocationPath` the file stores, and opening a
project writes nothing. New projects store `"."`, so the file can be committed;
existing files keep their stored value. The export folder is relative to the
project, and the first language is the main one.
