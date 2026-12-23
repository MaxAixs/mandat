import { test } from 'node:test'
import assert from 'node:assert/strict'

interface MediaModule {
  placeMedia: (html: string, media: { hasVideo: boolean; imageCount: number }) => MediaSegment[]
  splitTopLevelBlocks: (html: string) => string[]
}

type MediaSegment =
  | { type: 'text'; html: string }
  | { type: 'video' }
  | { type: 'image'; index: number }
  | { type: 'telegram'; post: string }

// splitTopLevelBlocks is new: a variable path keeps RED a runtime failure.
const modulePath: string = '../src/lib/media-placement'
const load = async () => (await import(modulePath)) as MediaModule

const P = (...names: string[]) => names.map((name) => `<p>${name}</p>`).join('')

function text(...names: string[]): MediaSegment {
  return { type: 'text', html: P(...names) }
}

function video(): MediaSegment {
  return { type: 'video' }
}

function image(index: number): MediaSegment {
  return { type: 'image', index }
}

test('splitTopLevelBlocks splits paragraphs and headings and keeps inline markup inside', async () => {
  const { splitTopLevelBlocks } = await load()
  const blocks = [
    '<p>a <strong>b <em>c</em></strong><br>d</p>',
    '<h2>Тема</h2>',
    '<h3><a href="/x">Мала</a></h3>',
    '<p><q>«e»</q></p>',
  ]

  assert.deepEqual(splitTopLevelBlocks(blocks.join('')), blocks)
  assert.deepEqual(splitTopLevelBlocks(`${blocks[0]}\n  ${blocks[1]}\n`), blocks.slice(0, 2))
  assert.deepEqual(splitTopLevelBlocks(''), [])
  assert.deepEqual(splitTopLevelBlocks('  \n '), [])
})

const cases: Array<{ name: string; html: string; video: boolean; images: number; expected: MediaSegment[] }> = [
  { name: 'no media keeps one text segment', html: P('P1', 'P2'), video: false, images: 0, expected: [text('P1', 'P2')] },
  { name: 'empty text without media', html: '', video: false, images: 0, expected: [] },
  { name: 'whitespace text without media', html: '  \n ', video: false, images: 0, expected: [] },
  { name: 'video after one block', html: P('A'), video: true, images: 0, expected: [text('A'), video()] },
  { name: 'video between two blocks', html: P('A', 'B'), video: true, images: 0, expected: [text('A'), video(), text('B')] },
  { name: 'video after two of three blocks', html: P('A', 'B', 'C'), video: true, images: 0, expected: [text('A', 'B'), video(), text('C')] },
  {
    name: 'video in the middle of six blocks',
    html: P('P1', 'P2', 'P3', 'P4', 'P5', 'P6'),
    video: true,
    images: 0,
    expected: [text('P1', 'P2', 'P3'), video(), text('P4', 'P5', 'P6')],
  },
  {
    name: 'two images through four blocks',
    html: P('P1', 'P2', 'P3', 'P4'),
    video: false,
    images: 2,
    expected: [text('P1'), image(0), text('P2', 'P3'), image(1), text('P4')],
  },
  {
    name: 'video between two images',
    html: P('P1', 'P2', 'P3', 'P4'),
    video: true,
    images: 2,
    expected: [text('P1'), image(0), text('P2'), video(), text('P3'), image(1), text('P4')],
  },
  { name: 'images sharing one gap', html: P('P1'), video: false, images: 3, expected: [text('P1'), image(0), image(1), image(2)] },
  { name: 'video before image on a shared gap', html: P('P1'), video: true, images: 1, expected: [text('P1'), video(), image(0)] },
  {
    name: 'video before image between two blocks',
    html: P('P1', 'P2'),
    video: true,
    images: 1,
    expected: [text('P1'), video(), image(0), text('P2')],
  },
  {
    name: 'more images than blocks',
    html: P('P1', 'P2'),
    video: false,
    images: 5,
    expected: [text('P1'), image(0), image(1), image(2), image(3), text('P2'), image(4)],
  },
  { name: 'empty text with video and images', html: '', video: true, images: 2, expected: [video(), image(0), image(1)] },
  { name: 'empty text with images', html: '', video: false, images: 2, expected: [image(0), image(1)] },
  { name: 'empty text with a video', html: '', video: true, images: 0, expected: [video()] },
  {
    name: 'headings count as blocks',
    html: '<h2>T</h2><p>A</p><h3>S</h3><p>B</p>',
    video: true,
    images: 0,
    expected: [{ type: 'text', html: '<h2>T</h2><p>A</p>' }, video(), { type: 'text', html: '<h3>S</h3><p>B</p>' }],
  },
  {
    name: 'lines of a paragraph are places for a video',
    html: '<p>a<br>b<br>c<br>d</p>',
    video: true,
    images: 0,
    expected: [text('a<br>b'), video(), text('c<br>d')],
  },
  {
    name: 'lines and paragraphs are counted together',
    html: '<p>A<br>B<br>C</p><p>D</p>',
    video: true,
    images: 0,
    expected: [text('A<br>B'), video(), text('C', 'D')],
  },
  {
    name: 'images between lines of mixed blocks',
    html: '<h2>T</h2><p>a<br>b<br>c</p>',
    video: false,
    images: 2,
    expected: [{ type: 'text', html: '<h2>T</h2>' }, image(0), text('a<br>b'), image(1), text('c')],
  },
  {
    name: 'no media keeps line breaks, double ones included',
    html: '<p>a<br><br>b<br>c</p><h2>T</h2><p>d</p>',
    video: false,
    images: 0,
    expected: [{ type: 'text', html: '<p>a<br><br>b<br>c</p><h2>T</h2><p>d</p>' }],
  },
  {
    name: 'a line break inside an inline tag does not split it',
    html: '<p><strong>a<br>b</strong></p>',
    video: true,
    images: 0,
    expected: [text('<strong>a<br>b</strong>'), video()],
  },
  {
    name: 'only the line break outside an inline tag splits',
    html: '<p><strong>a<br>b</strong><br>c</p>',
    video: true,
    images: 0,
    expected: [text('<strong>a<br>b</strong>'), video(), text('c')],
  },
]

for (const { name, html, video: hasVideo, images, expected } of cases) {
  test(`placeMedia: ${name}`, async () => {
    const { placeMedia } = await load()

    assert.deepEqual(placeMedia(html, { hasVideo, imageCount: images }), expected)
  })
}

const M = (photo: number) => `<figure data-photo="${photo}"></figure>`

const markerCases: typeof cases = [
  { name: 'a marker first', html: M(1) + P('A', 'B'), video: false, images: 1, expected: [image(0), text('A', 'B')] },
  { name: 'a marker last', html: P('A', 'B') + M(1), video: false, images: 1, expected: [text('A', 'B'), image(0)] },
  {
    name: 'a marker in the middle',
    html: P('A') + M(1) + P('B', 'C'),
    video: false,
    images: 1,
    expected: [text('A'), image(0), text('B', 'C')],
  },
  {
    name: 'two markers in a row keep the order of the text',
    html: P('A') + M(2) + M(1) + P('B'),
    video: false,
    images: 2,
    expected: [text('A'), image(1), image(0), text('B')],
  },
  {
    name: 'unmarked images are spread counting only themselves',
    html: P('P1', 'P2', 'P3', 'P4') + M(2),
    video: false,
    images: 3,
    expected: [text('P1'), image(0), text('P2', 'P3'), image(2), text('P4'), image(1)],
  },
  {
    name: 'markers are not lines for the video',
    html: P('P1') + M(1) + P('P2', 'P3', 'P4'),
    video: true,
    images: 1,
    expected: [text('P1'), image(0), text('P2'), video(), text('P3', 'P4')],
  },
  {
    name: 'a marker without an image and a marker of number zero are ignored',
    html: P('A') + M(3) + M(0) + P('B') + M(1),
    video: false,
    images: 1,
    expected: [text('A', 'B'), image(0)],
  },
  {
    name: 'a repeated marker is ignored',
    html: M(1) + P('A', 'B') + M(1),
    video: false,
    images: 1,
    expected: [image(0), text('A', 'B')],
  },
  {
    name: 'a marked image stays right after a heading',
    html: `${P('A')}<h2>T</h2>${M(1)}${P('B')}`,
    video: false,
    images: 1,
    expected: [{ type: 'text', html: '<p>A</p><h2>T</h2>' }, image(0), text('B')],
  },
  {
    name: 'a marker after a paragraph with line breaks',
    html: `<p>a<br>b</p>${M(1)}${P('c')}`,
    video: false,
    images: 1,
    expected: [text('a<br>b'), image(0), text('c')],
  },
  {
    name: 'at one gap the marked image comes before the video and the unmarked one',
    html: P('A') + M(2) + P('B'),
    video: true,
    images: 2,
    expected: [text('A'), image(1), video(), image(0), text('B')],
  },
  { name: 'only markers', html: M(2) + M(1), video: false, images: 2, expected: [image(1), image(0)] },
]

for (const { name, html, video: hasVideo, images, expected } of markerCases) {
  test(`placeMedia: ${name}`, async () => {
    const { placeMedia } = await load()

    assert.deepEqual(placeMedia(html, { hasVideo, imageCount: images }), expected)
  })
}

const T = (post: string) => `<figure data-telegram="${post}"></figure>`
const post = (value = 'mandat_ua/1969'): MediaSegment => ({ type: 'telegram', post: value })

const telegramCases: typeof cases = [
  { name: 'a Telegram post first', html: T('mandat_ua/1969') + P('A', 'B'), video: false, images: 0, expected: [post(), text('A', 'B')] },
  { name: 'a Telegram post last', html: P('A', 'B') + T('mandat_ua/1969'), video: false, images: 0, expected: [text('A', 'B'), post()] },
  {
    name: 'two Telegram posts in the middle',
    html: P('A') + T('mandat_ua/1969') + P('B') + T('durov/5') + P('C'),
    video: false,
    images: 0,
    expected: [text('A'), post(), text('B'), post('durov/5'), text('C')],
  },
  {
    name: 'a Telegram post before a marked photo',
    html: P('A') + T('mandat_ua/1969') + M(1) + P('B'),
    video: false,
    images: 1,
    expected: [text('A'), post(), image(0), text('B')],
  },
  {
    name: 'a Telegram post after a marked photo',
    html: P('A') + M(1) + T('mandat_ua/1969') + P('B'),
    video: false,
    images: 1,
    expected: [text('A'), image(0), post(), text('B')],
  },
  {
    name: 'a Telegram post is no line for the video and the unmarked photos',
    html: P('P1') + T('mandat_ua/1969') + P('P2', 'P3', 'P4'),
    video: true,
    images: 2,
    expected: [text('P1'), post(), image(0), text('P2'), video(), text('P3'), image(1), text('P4')],
  },
  {
    name: 'a Telegram post stays right after a heading',
    html: `${P('A')}<h2>T</h2>${T('mandat_ua/1969')}${P('B')}`,
    video: false,
    images: 0,
    expected: [{ type: 'text', html: '<p>A</p><h2>T</h2>' }, post(), text('B')],
  },
  { name: 'only a Telegram post', html: T('mandat_ua/1969'), video: false, images: 0, expected: [post()] },
]

for (const { name, html, video: hasVideo, images, expected } of telegramCases) {
  test(`placeMedia: ${name}`, async () => {
    const { placeMedia } = await load()

    assert.deepEqual(placeMedia(html, { hasVideo, imageCount: images }), expected)
  })
}
