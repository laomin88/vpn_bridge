// Run with @resvg/resvg-js on NODE_PATH to regenerate the checked-in assets.
const fs = require('node:fs')
const {Resvg} = require('@resvg/resvg-js')
function render(name, width, ...files) {
  const svg = fs.readFileSync('artwork/' + name + '.svg')
  const png = new Resvg(svg, {fitTo:{mode:'width',value:width}}).render().asPng()
  for (const file of files) fs.writeFileSync(file,png)
}
const android = 'android/app/src/main/res/drawable-nodpi/'
render('coast', 1200, 'ios/Harbor/coast.png', android+'coast.png')
render('icon',1024,'ios/Harbor/Assets.xcassets/AppIcon.appiconset/Icon.png')
render('icon',192,android+'launcher.png')
