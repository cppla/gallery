"use strict";
// A bounded-memory content identity: SHA256(concat(SHA256(each 8 MiB segment))).
// The fallback keeps resumable uploads available on a private HTTP deployment,
// where browsers do not expose SubtleCrypto. It runs off the UI thread.
const SHA256_K = new Uint32Array([
  0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,
  0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
  0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,
  0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
  0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,
  0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
  0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,
  0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2,
]);
function sha256Fallback(input) {
  const bytes = new Uint8Array(input), length = bytes.length;
  const padded = new Uint8Array(Math.ceil((length + 9) / 64) * 64);
  padded.set(bytes); padded[length] = 0x80;
  const view = new DataView(padded.buffer);
  view.setUint32(padded.length - 8, Math.floor(length / 0x20000000));
  view.setUint32(padded.length - 4, (length * 8) >>> 0);
  const h = new Uint32Array([0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19]);
  const w = new Uint32Array(64), rotr = (x,n) => (x >>> n) | (x << (32-n));
  for (let offset = 0; offset < padded.length; offset += 64) {
    for (let i=0;i<16;i++) w[i]=view.getUint32(offset+i*4);
    for (let i=16;i<64;i++) {
      const x=w[i-15], y=w[i-2];
      w[i]=(w[i-16]+(rotr(x,7)^rotr(x,18)^(x>>>3))+w[i-7]+(rotr(y,17)^rotr(y,19)^(y>>>10)))>>>0;
    }
    let [a,b,c,d,e,f,g,j]=h;
    for (let i=0;i<64;i++) {
      const t1=(j+(rotr(e,6)^rotr(e,11)^rotr(e,25))+((e&f)^(~e&g))+SHA256_K[i]+w[i])>>>0;
      const t2=((rotr(a,2)^rotr(a,13)^rotr(a,22))+((a&b)^(a&c)^(b&c)))>>>0;
      j=g;g=f;f=e;e=(d+t1)>>>0;d=c;c=b;b=a;a=(t1+t2)>>>0;
    }
    [a,b,c,d,e,f,g,j].forEach((value,i)=>{h[i]=(h[i]+value)>>>0;});
  }
  const output=new Uint8Array(32), result=new DataView(output.buffer);
  h.forEach((value,i)=>result.setUint32(i*4,value));
  return output;
}
async function digest(bytes) {
  return self.crypto?.subtle ? new Uint8Array(await self.crypto.subtle.digest("SHA-256",bytes)) : sha256Fallback(bytes);
}
self.onmessage = async ({data: {file}}) => {
  try {
    const chunkSize=8*1024*1024, count=Math.ceil(file.size/chunkSize);
    // Practical upper bound matches deployment upload limits, avoiding an
    // unbounded digest accumulator for a malformed message to this worker.
    if (count > 131072) throw Error("文件过大");
    const digests=new Uint8Array(count*32);
    for(let index=0;index<count;index++) {
      const buffer=await file.slice(index*chunkSize,(index+1)*chunkSize).arrayBuffer();
      digests.set(await digest(buffer),index*32);
      self.postMessage({progress:(index+1)/count*100});
    }
    const hash=await digest(digests);
    self.postMessage({fingerprint:Array.from(hash,x=>x.toString(16).padStart(2,"0")).join("")});
  } catch(error) { self.postMessage({error:error.message || "文件校验失败"}); }
};
