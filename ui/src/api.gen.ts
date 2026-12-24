// Written by `make types` from the Go types. Don't edit.

export type Drawing = {
  machines: DrawnMachine[]
  links: DrawnLink[]
}

export type DrawnMachine = {
  id: string
  name: string
  kind: string
  x: number
  y: number
}

export type DrawnLink = {
  from: string
  to: string
}

export type PlaceRequest = {
  x: number
  y: number
}
