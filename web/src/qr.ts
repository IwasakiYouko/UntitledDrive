// SPDX-License-Identifier: AGPL-3.0-only
// Local ISO/IEC 18004:2015 QR Code encoder (Byte mode, Versions 1-20, ECC M with L fallback).
// Stateless, zero external dependencies, zero network/CDN calls, and zero payload caching.

export interface QRMatrix {
  version:number
  ecLevel:'M'|'L'
  size:number
  modules:Uint8Array
}

// Alignment pattern center coordinates for Versions 1-20 (ISO/IEC 18004 Table E.1).
const ALIGN:readonly (readonly number[])[]=[
  [],
  [],
  [6,18],
  [6,22],
  [6,26],
  [6,30],
  [6,34],
  [6,22,38],
  [6,24,42],
  [6,26,46],
  [6,28,50],
  [6,30,54],
  [6,32,58],
  [6,34,62],
  [6,26,46,66],
  [6,26,48,70],
  [6,26,50,74],
  [6,30,54,78],
  [6,30,56,82],
  [6,30,58,86],
  [6,34,62,90]
]

// Reed-Solomon [ecCodewordsPerBlock, numBlocks] for Versions 1-20 (ISO/IEC 18004 Table 9).
const RS_M:readonly (readonly [number,number])[]=[
  [0,0],
  [10,1],[16,1],[26,1],[18,2],[24,2],
  [16,4],[18,4],[22,4],[22,5],[26,5],
  [30,5],[22,8],[22,9],[24,9],[24,10],
  [28,10],[28,11],[26,13],[26,14],[26,16]
]

const RS_L:readonly (readonly [number,number])[]=[
  [0,0],
  [7,1],[10,1],[15,1],[20,1],[26,1],
  [18,2],[20,2],[24,2],[30,2],[18,4],
  [20,4],[24,4],[26,4],[30,4],[22,6],
  [24,6],[28,6],[30,6],[28,7],[28,8]
]

function rawDataModules(version:number):number{
  let total=(16*version+128)*version+64
  if(version>=2){
    const n=ALIGN[version].length
    total-=(25*n-10)*n-55
    if(version>=7)total-=36
  }
  return total
}

function gfMul(a:number,b:number):number{
  let res=0,x=a,y=b
  for(let i=0;i<8;i++){
    if((y&1)!==0)res^=x
    const hi=x&0x80
    x=(x<<1)&0xff
    if(hi!==0)x^=0x1d
    y>>>=1
  }
  return res
}

function rsGenerator(degree:number):Uint8Array{
  const poly=new Uint8Array(degree)
  poly[degree-1]=1
  let root=1
  for(let i=0;i<degree;i++){
    for(let j=0;j<degree;j++){
      poly[j]=gfMul(poly[j],root)
      if(j+1<degree)poly[j]^=poly[j+1]
    }
    root=gfMul(root,2)
  }
  return poly
}

function rsRemainder(data:Uint8Array,gen:Uint8Array):Uint8Array{
  const rem=new Uint8Array(gen.length)
  for(let i=0;i<data.length;i++){
    const factor=data[i]^rem[0]
    rem.copyWithin(0,1)
    rem[rem.length-1]=0
    for(let j=0;j<gen.length;j++){
      rem[j]^=gfMul(gen[j],factor)
    }
  }
  return rem
}

function bchRemainder(val:number,poly:number,degree:number):number{
  let rem=val<<degree
  for(let bit=degree+10;bit>=degree;bit--){
    if(((rem>>>bit)&1)!==0)rem^=poly<<(bit-degree)
  }
  return rem
}

function formatBits(ecLevel:'M'|'L',mask:number):number{
  // ISO/IEC 18004 Table 25: M = 00 (0), L = 01 (1).
  const ecIndicator=ecLevel==='M'?0:1
  const data=(ecIndicator<<3)|(mask&7)
  return ((data<<10)|bchRemainder(data,0x537,10))^0x5412
}

function versionBits(version:number):number{
  return (version<<12)|bchRemainder(version,0x1f25,12)
}

function selectSpec(byteLen:number):{version:number;ecLevel:'M'|'L';ecPerBlock:number;numBlocks:number;totalCodewords:number;dataCodewords:number}|null{
  for(const ecLevel of ['M','L'] as const){
    const table=ecLevel==='M'?RS_M:RS_L
    for(let version=1;version<=20;version++){
      const totalCodewords=rawDataModules(version)>>3
      const [ecPerBlock,numBlocks]=table[version]
      const dataCodewords=totalCodewords-ecPerBlock*numBlocks
      const countBits=version<10?8:16
      const neededBits=4+countBits+byteLen*8
      if(neededBits<=dataCodewords*8){
        return {version,ecLevel,ecPerBlock,numBlocks,totalCodewords,dataCodewords}
      }
    }
  }
  return null
}

function buildDataCodewords(bytes:Uint8Array,version:number,dataCodewords:number):Uint8Array{
  const out=new Uint8Array(dataCodewords)
  let bitPos=0
  const pushBits=(val:number,len:number)=>{
    for(let i=len-1;i>=0;i--){
      if(((val>>>i)&1)!==0){
        out[bitPos>>3]|=1<<(7-(bitPos&7))
      }
      bitPos++
    }
  }
  // Byte mode indicator (0100) + byte length + raw UTF-8 payload.
  pushBits(0b0100,4)
  pushBits(bytes.length,version<10?8:16)
  for(let i=0;i<bytes.length;i++)pushBits(bytes[i],8)
  // Terminator (up to 4 zero bits) and byte alignment padding.
  const capBits=dataCodewords*8
  bitPos=Math.min(capBits,bitPos+4)
  if((bitPos&7)!==0)bitPos+=(8-(bitPos&7))
  let byteIdx=bitPos>>3
  let pad=0xec
  while(byteIdx<dataCodewords){
    out[byteIdx++]=pad
    pad=pad===0xec?0x11:0xec
  }
  return out
}

function interleaveCodewords(data:Uint8Array,totalCodewords:number,ecPerBlock:number,numBlocks:number):Uint8Array{
  const g2Blocks=totalCodewords%numBlocks
  const g1Blocks=numBlocks-g2Blocks
  const shortDataLen=Math.floor(data.length/numBlocks)
  const gen=rsGenerator(ecPerBlock)
  const dataBlocks:Uint8Array[]=[]
  const ecBlocks:Uint8Array[]=[]
  let offset=0
  for(let b=0;b<numBlocks;b++){
    const len=shortDataLen+(b>=g1Blocks?1:0)
    const slice=data.subarray(offset,offset+len)
    offset+=len
    dataBlocks.push(slice)
    ecBlocks.push(rsRemainder(slice,gen))
  }
  const out=new Uint8Array(totalCodewords)
  let pos=0
  const maxDataLen=shortDataLen+(g2Blocks>0?1:0)
  for(let i=0;i<maxDataLen;i++){
    for(let b=0;b<numBlocks;b++){
      if(i<dataBlocks[b].length)out[pos++]=dataBlocks[b][i]
    }
  }
  for(let i=0;i<ecPerBlock;i++){
    for(let b=0;b<numBlocks;b++){
      out[pos++]=ecBlocks[b][i]
    }
  }
  return out
}

function drawFormat(modules:Uint8Array,size:number,bits:number){
  // Copy 1 around top-left finder (bit 14 at (8,0) down to bit 0 at (0,8)).
  const rowCols=[0,1,2,3,4,5,7,8]
  for(let i=0;i<8;i++)modules[8*size+rowCols[i]]=(bits>>>(14-i))&1
  const colRows=[7,5,4,3,2,1,0]
  for(let i=0;i<7;i++)modules[colRows[i]*size+8]=(bits>>>(6-i))&1
  // Copy 2 beside bottom-left and top-right finders.
  for(let i=0;i<7;i++)modules[(size-1-i)*size+8]=(bits>>>(14-i))&1
  for(let i=0;i<8;i++)modules[8*size+(size-8+i)]=(bits>>>(7-i))&1
  // Fixed dark module at (size - 8, 8).
  modules[(size-8)*size+8]=1
}

function maskBit(mask:number,r:number,c:number):boolean{
  switch(mask){
    case 0:return ((r+c)&1)===0
    case 1:return (r&1)===0
    case 2:return c%3===0
    case 3:return (r+c)%3===0
    case 4:return (((r>>1)+Math.floor(c/3))&1)===0
    case 5:return ((r*c)&1)+((r*c)%3)===0
    case 6:return ((((r*c)&1)+((r*c)%3))&1)===0
    default:return ((((r+c)&1)+((r*c)%3))&1)===0
  }
}

function penaltyScore(modules:Uint8Array,size:number):number{
  let penalty=0
  // N1: 5+ consecutive same-color modules in rows and columns.
  for(let r=0;r<size;r++){
    let runColor=modules[r*size],runLen=1
    for(let c=1;c<size;c++){
      const v=modules[r*size+c]
      if(v===runColor){
        runLen++
      }else{
        if(runLen>=5)penalty+=3+(runLen-5)
        runColor=v;runLen=1
      }
    }
    if(runLen>=5)penalty+=3+(runLen-5)
  }
  for(let c=0;c<size;c++){
    let runColor=modules[c],runLen=1
    for(let r=1;r<size;r++){
      const v=modules[r*size+c]
      if(v===runColor){
        runLen++
      }else{
        if(runLen>=5)penalty+=3+(runLen-5)
        runColor=v;runLen=1
      }
    }
    if(runLen>=5)penalty+=3+(runLen-5)
  }
  // N2: 2x2 blocks of the same color.
  for(let r=0;r<size-1;r++){
    for(let c=0;c<size-1;c++){
      const v=modules[r*size+c]
      if(v===modules[r*size+c+1]&&v===modules[(r+1)*size+c]&&v===modules[(r+1)*size+c+1]){
        penalty+=3
      }
    }
  }
  // N3: finder-like 1:1:3:1:1 patterns preceded or followed by 4 light modules.
  for(let r=0;r<size;r++){
    let bits=0
    for(let c=0;c<size;c++){
      bits=((bits<<1)|modules[r*size+c])&0x7ff
      if(c>=10&&(bits===0x5d0||bits===0x05d))penalty+=40
    }
  }
  for(let c=0;c<size;c++){
    let bits=0
    for(let r=0;r<size;r++){
      bits=((bits<<1)|modules[r*size+c])&0x7ff
      if(r>=10&&(bits===0x5d0||bits===0x05d))penalty+=40
    }
  }
  // N4: dark module balance deviation from 50% in 5% steps.
  let dark=0
  for(let i=0;i<modules.length;i++)dark+=modules[i]
  const total=size*size
  penalty+=Math.floor(Math.abs(dark*20-total*10)/total)*10
  return penalty
}

export function encodeQR(text:string):QRMatrix|null{
  if(!text)return null
  const bytes=new TextEncoder().encode(text)
  const spec=selectSpec(bytes.length)
  if(!spec)return null
  const {version,ecLevel,ecPerBlock,numBlocks,totalCodewords,dataCodewords}=spec
  const dataCW=buildDataCodewords(bytes,version,dataCodewords)
  const allCW=interleaveCodewords(dataCW,totalCodewords,ecPerBlock,numBlocks)

  const size=17+4*version
  const base=new Uint8Array(size*size)
  const isFunc=new Uint8Array(size*size)
  const setFunc=(r:number,c:number,dark:number)=>{
    if(r<0||r>=size||c<0||c>=size)return
    base[r*size+c]=dark
    isFunc[r*size+c]=1
  }

  // Timing patterns (row 6 and col 6).
  for(let i=0;i<size;i++){
    const bit=(i&1)===0?1:0
    setFunc(6,i,bit)
    setFunc(i,6,bit)
  }

  // Three 7x7 finder patterns with 1-module light separators.
  const placeFinder=(top:number,left:number)=>{
    for(let dr=-1;dr<=7;dr++){
      for(let dc=-1;dc<=7;dc++){
        const r=top+dr,c=left+dc
        if(r<0||r>=size||c<0||c>=size)continue
        const inOuter=dr>=0&&dr<=6&&dc>=0&&dc<=6
        const border=dr===0||dr===6||dc===0||dc===6
        const center=dr>=2&&dr<=4&&dc>=2&&dc<=4
        setFunc(r,c,inOuter&&(border||center)?1:0)
      }
    }
  }
  placeFinder(0,0)
  placeFinder(0,size-7)
  placeFinder(size-7,0)

  // Alignment patterns (5x5), skipping overlaps with the three finder corners.
  const coords=ALIGN[version]
  for(let i=0;i<coords.length;i++){
    for(let j=0;j<coords.length;j++){
      if((i===0&&j===0)||(i===0&&j===coords.length-1)||(i===coords.length-1&&j===0))continue
      const cy=coords[i],cx=coords[j]
      for(let dr=-2;dr<=2;dr++){
        for(let dc=-2;dc<=2;dc++){
          const dark=Math.max(Math.abs(dr),Math.abs(dc))!==1?1:0
          setFunc(cy+dr,cx+dc,dark)
        }
      }
    }
  }

  // Reserve format info cells (actual bits depend on chosen mask).
  for(let i=0;i<=8;i++){
    if(i!==6){setFunc(8,i,0);setFunc(i,8,0)}
  }
  for(let i=0;i<8;i++)setFunc(8,size-8+i,0)
  for(let i=0;i<7;i++)setFunc(size-1-i,8,0)
  setFunc(size-8,8,1)

  // Version info blocks (3x6) for Version 7+.
  if(version>=7){
    const vb=versionBits(version)
    for(let i=0;i<18;i++){
      const bit=(vb>>>i)&1
      const a=Math.floor(i/3)
      const b=size-11+(i%3)
      setFunc(a,b,bit)
      setFunc(b,a,bit)
    }
  }

  // Zigzag placement of interleaved codewords (MSB first; remainder bits stay 0).
  let bitIndex=0
  const totalBits=allCW.length*8
  let upward=true
  for(let right=size-1;right>=1;right-=2){
    if(right===6)right=5
    for(let step=0;step<size;step++){
      const r=upward?size-1-step:step
      for(let dx=0;dx<2;dx++){
        const c=right-dx
        const idx=r*size+c
        if(isFunc[idx])continue
        let bit=0
        if(bitIndex<totalBits){
          bit=(allCW[bitIndex>>3]>>>(7-(bitIndex&7)))&1
          bitIndex++
        }
        base[idx]=bit
      }
    }
    upward=!upward
  }

  // Evaluate all 8 mask patterns and select the minimum-penalty symbol.
  let bestMask=0,bestPenalty=Number.POSITIVE_INFINITY
  let bestModules:Uint8Array|null=null
  for(let mask=0;mask<8;mask++){
    const cand=new Uint8Array(base)
    for(let r=0;r<size;r++){
      for(let c=0;c<size;c++){
        const idx=r*size+c
        if(!isFunc[idx]&&maskBit(mask,r,c))cand[idx]^=1
      }
    }
    drawFormat(cand,size,formatBits(ecLevel,mask))
    const p=penaltyScore(cand,size)
    if(p<bestPenalty){
      bestPenalty=p
      bestMask=mask
      bestModules=cand
    }
  }
  if(!bestModules){
    bestModules=base
    drawFormat(bestModules,size,formatBits(ecLevel,bestMask))
  }
  return {version,ecLevel,size,modules:bestModules}
}

export function renderQR(text:string,ariaLabel:string):SVGSVGElement|null{
  const qr=encodeQR(text)
  if(!qr)return null
  const quiet=4
  const dim=qr.size+quiet*2
  const ns='http://www.w3.org/2000/svg'
  const svg=document.createElementNS(ns,'svg')
  svg.setAttribute('viewBox',`0 0 ${dim} ${dim}`)
  svg.setAttribute('preserveAspectRatio','xMidYMid meet')
  svg.setAttribute('class','qrSvg')
  svg.setAttribute('role','img')
  svg.setAttribute('aria-label',ariaLabel)
  svg.setAttribute('focusable','false')
  svg.setAttribute('shape-rendering','crispEdges')

  const bg=document.createElementNS(ns,'rect')
  bg.setAttribute('width',String(dim))
  bg.setAttribute('height',String(dim))
  bg.setAttribute('fill','#ffffff')
  bg.setAttribute('stroke','none')
  svg.append(bg)

  const parts:string[]=[]
  for(let r=0;r<qr.size;r++){
    let c=0
    while(c<qr.size){
      if(!qr.modules[r*qr.size+c]){c++;continue}
      const start=c
      while(c<qr.size&&qr.modules[r*qr.size+c])c++
      const len=c-start
      parts.push(`M${start+quiet} ${r+quiet}h${len}v1h-${len}z`)
    }
  }
  const path=document.createElementNS(ns,'path')
  path.setAttribute('d',parts.join(''))
  path.setAttribute('fill','#000000')
  path.setAttribute('stroke','none')
  svg.append(path)
  return svg
}
