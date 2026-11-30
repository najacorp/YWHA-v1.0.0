use std::{
    env,
    io::{Read, Write},
    net::TcpListener,
};

fn main() -> std::io::Result<()> {
    let port = env::var("PORT").unwrap_or_else(|_| "8080".into());
    let server = TcpListener::bind(format!("0.0.0.0:{port}"))?;
    for connection in server.incoming() {
        let Ok(mut stream) = connection else { continue };
        let mut request = [0; 4096];
        if stream.read(&mut request).is_err() {
            continue;
        }
        let body = "Faro · Rust HTTP\n";
        let _ = write!(
            stream,
            "HTTP/1.1 200 OK\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            body.len(),
            body
        );
    }
    Ok(())
}
