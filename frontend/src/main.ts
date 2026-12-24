import { bootstrapApplication } from '@angular/platform-browser';
import { appConfig } from './app/app.config';
import { rootOf } from './app/v2/root';

rootOf(location)
  .then((root) => bootstrapApplication(root, appConfig))
  .catch((err) => console.error(err));
