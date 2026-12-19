import { readFileSync, writeFileSync } from 'node:fs'
import { Resvg } from '@resvg/resvg-js'

// Render the same original vector mark used by the desktop navigation.
const icon = new Resvg(readFileSync('public/guanwei.svg'), {
  fitTo: { mode: 'width', value: 256 },
})
writeFileSync('dist/icon.png', icon.render().asPng())
